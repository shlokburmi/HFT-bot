package bot

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

const activeRFQsKey = "rfq:active:map"

type reserveMeta struct {
	Sport     string   `json:"sport"`
	Amount    int64    `json:"amount"`
	Tickers   []string `json:"tickers"`
	CreatedAt int64    `json:"created_at"`
}

// tryReserveScript atomically checks exposure limits (actual + pending) and reserves payout.
// Reserve keys have no TTL — pending is released only via ReleaseReservation or CommitReservation.
// KEYS[1]=circuit:global KEYS[2]=sportExp KEYS[3]=dailyExp KEYS[4]=pendingSport KEYS[5]=pendingDaily
// KEYS[6]=reserveKey KEYS[7..6+n]=legExp KEYS[7+n..6+2n]=pendingLeg
// ARGV[1]=amount ARGV[2]=sportLimit ARGV[3]=dailyLimit ARGV[4]=legLimit ARGV[5]=numLegs
var tryReserveScript = redis.NewScript(`
local amount = tonumber(ARGV[1])
local sportLimit = tonumber(ARGV[2])
local dailyLimit = tonumber(ARGV[3])
local legLimit = tonumber(ARGV[4])
local numLegs = tonumber(ARGV[5])

if redis.call('GET', KEYS[1]) == 'HALT' then
  return -1
end

local sportExp = tonumber(redis.call('GET', KEYS[2]) or '0')
local dailyExp = tonumber(redis.call('GET', KEYS[3]) or '0')
local pendingSport = tonumber(redis.call('GET', KEYS[4]) or '0')
local pendingDaily = tonumber(redis.call('GET', KEYS[5]) or '0')

if sportExp + pendingSport + amount > sportLimit then return 0 end
if dailyExp + pendingDaily + amount > dailyLimit then return 0 end

for i = 1, numLegs do
  local legExpKey = KEYS[6 + i]
  local pendingLegKey = KEYS[6 + numLegs + i]
  local legExp = tonumber(redis.call('GET', legExpKey) or '0')
  local pendingLeg = tonumber(redis.call('GET', pendingLegKey) or '0')
  if legExp + pendingLeg + amount > legLimit then return 0 end
end

redis.call('INCRBY', KEYS[4], amount)
redis.call('INCRBY', KEYS[5], amount)
for i = 1, numLegs do
  redis.call('INCRBY', KEYS[6 + numLegs + i], amount)
end
redis.call('SET', KEYS[6], amount)
return 1
`)

// releaseReserveScript releases pending exposure for an RFQ.
// KEYS[1]=reserveKey KEYS[2]=pendingSport KEYS[3]=pendingDaily KEYS[4..]=pendingLeg
var releaseReserveScript = redis.NewScript(`
local amount = redis.call('GET', KEYS[1])
if not amount then return 0 end
amount = tonumber(amount)
redis.call('DECRBY', KEYS[2], amount)
redis.call('DECRBY', KEYS[3], amount)
local numLegs = tonumber(ARGV[1])
for i = 1, numLegs do
  redis.call('DECRBY', KEYS[3 + i], amount)
end
redis.call('DEL', KEYS[1])
return 1
`)

// forceReleasePendingScript drops orphaned pending exposure when the reserve key is already gone.
// KEYS[1]=pendingSport KEYS[2]=pendingDaily KEYS[3..]=pendingLeg
// ARGV[1]=amount ARGV[2]=numLegs
var forceReleasePendingScript = redis.NewScript(`
local amount = tonumber(ARGV[1])
local numLegs = tonumber(ARGV[2])
if amount <= 0 then return 0 end
redis.call('DECRBY', KEYS[1], amount)
redis.call('DECRBY', KEYS[2], amount)
for i = 1, numLegs do
  redis.call('DECRBY', KEYS[2 + i], amount)
end
return 1
`)

// commitReserveScript moves pending reservation into confirmed exposure on fill.
// KEYS[1]=reserveKey KEYS[2]=sportExp KEYS[3]=dailyExp KEYS[4]=pendingSport KEYS[5]=pendingDaily
// KEYS[6..5+n]=legExp KEYS[6+n..5+2n]=pendingLeg
var commitReserveScript = redis.NewScript(`
local amount = redis.call('GET', KEYS[1])
if not amount then return 0 end
amount = tonumber(amount)

local numLegs = tonumber(ARGV[1])
redis.call('DECRBY', KEYS[4], amount)
redis.call('DECRBY', KEYS[5], amount)
redis.call('INCRBY', KEYS[2], amount)
redis.call('INCRBY', KEYS[3], amount)
redis.call('INCRBY', 'version:exposure', 1)

for i = 1, numLegs do
  local legExpKey = KEYS[5 + i]
  local pendingLegKey = KEYS[5 + numLegs + i]
  redis.call('DECRBY', pendingLegKey, amount)
  redis.call('INCRBY', legExpKey, amount)
end
redis.call('DEL', KEYS[1])
return 1
`)

// forceRebuildExposureScript updates the daily total ONLY if the OCC version matches.
// ARGV[1] = expectedVersion, ARGV[2] = expectedTotal
var forceRebuildExposureScript = redis.NewScript(`
local currentVersion = tonumber(redis.call('GET', 'version:exposure') or '0')
local expectedVersion = tonumber(ARGV[1])
local expectedTotal = tonumber(ARGV[2])

if currentVersion == expectedVersion then
    if expectedTotal > 0 then
        redis.call('SET', 'exposure:daily:total', expectedTotal)
    else
        redis.call('DEL', 'exposure:daily:total')
    end
    return 1
end
return 0
`)

func reserveKey(rfqID string) string             { return fmt.Sprintf("reserve:rfq:%s", rfqID) }
func reserveMetaKey(rfqID string) string          { return fmt.Sprintf("reserve:meta:%s", rfqID) }
func processingKey(rfqID string) string           { return fmt.Sprintf("rfq:processing:%s", rfqID) }
func requoteLockKey(rfqID string) string          { return fmt.Sprintf("rfq:requote:lock:%s", rfqID) }
func requoteThrottleKey(rfqID string) string      { return fmt.Sprintf("rfq:requote:throttle:%s", rfqID) }
func pendingSportKey(sport string) string        { return fmt.Sprintf("exposure:pending:sport:%s", sport) }
func pendingDailyKey() string                    { return "exposure:pending:daily:total" }
func pendingLegKey(ticker string) string         { return fmt.Sprintf("exposure:pending:leg:%s", ticker) }

func (re *RiskEngine) limitValues(ctx context.Context, sport string) (sportLimit, dailyLimit, legLimit int64) {
	sportLimitKey := fmt.Sprintf("config:limit:sport:%s", sport)
	sportLimit = re.getConfigInt64(sportLimitKey, -1)
	if sportLimit == -1 {
		sportLimit = re.getConfigInt64("config:limit:sport", 0)
	}

	dailyLimit = re.getConfigInt64("config:limit:daily", 0)
	legLimit = re.getConfigInt64("config:limit:leg", 0)
	return
}

func (re *RiskEngine) saveReserveMeta(ctx context.Context, rfqID, sport string, amount int64, tickers []string) {
	meta := reserveMeta{
		Sport:     sport,
		Amount:    amount,
		Tickers:   tickers,
		CreatedAt: time.Now().Unix(),
	}
	data, err := json.Marshal(meta)
	if err != nil {
		return
	}
	re.rdb.Set(ctx, reserveMetaKey(rfqID), data, 0)
}

func (re *RiskEngine) loadReserveMeta(ctx context.Context, rfqID string) reserveMeta {
	raw, err := re.rdb.Get(ctx, reserveMetaKey(rfqID)).Result()
	if err != nil || raw == "" {
		return reserveMeta{}
	}

	var meta reserveMeta
	if err := json.Unmarshal([]byte(raw), &meta); err == nil && meta.Sport != "" {
		return meta
	}

	// Backward compatibility: legacy meta stored sport as a plain string.
	return reserveMeta{Sport: raw}
}

func (re *RiskEngine) releasePending(ctx context.Context, rfqID, sport string, tickers []string, amount int64) error {
	meta := re.loadReserveMeta(ctx, rfqID)
	if sport == "" {
		sport = meta.Sport
	}
	if len(tickers) == 0 {
		tickers = meta.Tickers
	}
	if amount <= 0 {
		amount, _ = re.rdb.Get(ctx, reserveKey(rfqID)).Int64()
	}
	if amount <= 0 {
		amount = meta.Amount
	}
	if sport == "" {
		sport = "UNKNOWN"
	}

	keys := []string{reserveKey(rfqID), pendingSportKey(sport), pendingDailyKey()}
	for _, t := range tickers {
		keys = append(keys, pendingLegKey(t))
	}

	released, err := releaseReserveScript.Run(ctx, re.rdb, keys, len(tickers)).Int64()
	if err != nil {
		return err
	}

	if released == 0 && amount > 0 {
		forceKeys := []string{pendingSportKey(sport), pendingDailyKey()}
		for _, t := range tickers {
			forceKeys = append(forceKeys, pendingLegKey(t))
		}
		if _, err := forceReleasePendingScript.Run(ctx, re.rdb, forceKeys, amount, len(tickers)).Int64(); err != nil {
			return err
		}
		re.log.Warn("released orphaned pending exposure", "rfq_id", rfqID, "amount_cents", amount, "sport", sport)
	}

	re.rdb.Del(ctx, reserveMetaKey(rfqID))
	return nil
}

// TryReserve atomically checks limits and holds pending exposure until fill or release.
func (re *RiskEngine) TryReserve(ctx context.Context, rfqID, sport string, tickers []string, payoutRiskCents int64) (bool, string) {
	// Guard: respect the global halt even for zero or negative risk quotes
	if halt, _ := re.rdb.Get(ctx, "circuit:global").Result(); halt == "HALT" {
		return false, "global_halt"
	}

	if payoutRiskCents <= 0 {
		return true, ""
	}

	for _, t := range tickers {
		blocked, _ := re.rdb.Get(ctx, fmt.Sprintf("circuit:leg:%s", t)).Result()
		if blocked == "BLOCKED" {
			return false, fmt.Sprintf("leg_blocked:%s", t)
		}
	}

	_ = re.ReleaseReservation(ctx, rfqID, sport, tickers)

	sportLimit, dailyLimit, legLimit := re.limitValues(ctx, sport)

	keys := []string{
		"circuit:global",
		fmt.Sprintf("exposure:sport:%s", sport),
		"exposure:daily:total",
		pendingSportKey(sport),
		pendingDailyKey(),
		reserveKey(rfqID),
	}
	for _, t := range tickers {
		keys = append(keys, fmt.Sprintf("exposure:leg:%s", t))
	}
	for _, t := range tickers {
		keys = append(keys, pendingLegKey(t))
	}

	res, err := tryReserveScript.Run(ctx, re.rdb, keys,
		payoutRiskCents, sportLimit, dailyLimit, legLimit, len(tickers),
	).Int64()
	if err != nil {
		re.log.Error("TryReserve script failed", "err", err, "rfq_id", rfqID)
		return false, "reserve_script_error"
	}
	switch res {
	case 1:
		re.saveReserveMeta(ctx, rfqID, sport, payoutRiskCents, tickers)
		for _, t := range tickers {
			re.rdb.Set(ctx, fmt.Sprintf("risk:meta:leg_sport:%s", t), sport, 0)
		}
		return true, ""
	case -1:
		return false, "global_halt"
	default:
		return false, "exposure_limit"
	}
}

// ReleaseReservation drops pending exposure for an RFQ that was not filled.
func (re *RiskEngine) ReleaseReservation(ctx context.Context, rfqID, sport string, tickers []string) error {
	return re.releasePending(ctx, rfqID, sport, tickers, 0)
}

// ReconcileOrphanedPending clears pending counters that no longer have a matching reserve key.
// This repairs leaks from older builds that used expiring reserve keys.
func (re *RiskEngine) ReconcileOrphanedPending(ctx context.Context) {
	iter := re.rdb.Scan(ctx, 0, "reserve:meta:*", 100).Iterator()
	for iter.Next(ctx) {
		metaKey := iter.Val()
		rfqID := strings.TrimPrefix(metaKey, "reserve:meta:")
		if rfqID == "" {
			continue
		}

		meta := re.loadReserveMeta(ctx, rfqID)
		isStale := false
		if meta.CreatedAt == 0 {
			// Legacy key with no timestamp; since we just started the new build, it is definitely stale.
			isStale = true
		} else if time.Since(time.Unix(meta.CreatedAt, 0)) > 5*time.Minute {
			// Key is older than 5 minutes; definitely stale.
			isStale = true
		}

		if isStale {
			re.log.Warn("reconciliation: cleaning up stale/leaked pending reservation", "rfq_id", rfqID, "amount_cents", meta.Amount, "sport", meta.Sport)
			if err := re.releasePending(ctx, rfqID, meta.Sport, meta.Tickers, meta.Amount); err != nil {
				re.log.Error("failed to release stale pending exposure", "rfq_id", rfqID, "err", err)
			}
			continue
		}

		exists, err := re.rdb.Exists(ctx, reserveKey(rfqID)).Result()
		if err != nil || exists > 0 {
			continue
		}
		if err := re.releasePending(ctx, rfqID, meta.Sport, meta.Tickers, meta.Amount); err != nil {
			re.log.Error("failed to reconcile orphaned pending exposure", "rfq_id", rfqID, "err", err)
		}
	}
	if err := iter.Err(); err != nil {
		re.log.Error("pending reconcile scan failed", "err", err)
	}

	reserveTotal := re.sumActiveReserveAmounts(ctx)
	pendingDaily, _ := re.rdb.Get(ctx, pendingDailyKey()).Int64()
	if pendingDaily != reserveTotal {
		re.log.Warn("pending exposure mismatch — rebuilding from active reserves",
			"pending_daily", pendingDaily, "reserve_total", reserveTotal)
		re.rebuildPendingFromActiveReserves(ctx)
	}
}

func (re *RiskEngine) sumActiveReserveAmounts(ctx context.Context) int64 {
	var total int64
	iter := re.rdb.Scan(ctx, 0, "reserve:rfq:*", 100).Iterator()
	for iter.Next(ctx) {
		amount, _ := re.rdb.Get(ctx, iter.Val()).Int64()
		total += amount
	}
	return total
}

func (re *RiskEngine) rebuildPendingFromActiveReserves(ctx context.Context) {
	iter := re.rdb.Scan(ctx, 0, "exposure:pending:*", 100).Iterator()
	for iter.Next(ctx) {
		re.rdb.Del(ctx, iter.Val())
	}

	resIter := re.rdb.Scan(ctx, 0, "reserve:rfq:*", 100).Iterator()
	for resIter.Next(ctx) {
		key := resIter.Val()
		rfqID := strings.TrimPrefix(key, "reserve:rfq:")
		meta := re.loadReserveMeta(ctx, rfqID)
		amount, _ := re.rdb.Get(ctx, key).Int64()
		if amount <= 0 {
			amount = meta.Amount
		}
		if amount <= 0 || meta.Sport == "" {
			continue
		}

		re.rdb.IncrBy(ctx, pendingSportKey(meta.Sport), amount)
		re.rdb.IncrBy(ctx, pendingDailyKey(), amount)
		for _, t := range meta.Tickers {
			if t != "" {
				re.rdb.IncrBy(ctx, pendingLegKey(t), amount)
			}
		}
	}
}

// CommitReservation converts pending exposure into confirmed exposure on fill.
func (re *RiskEngine) CommitReservation(ctx context.Context, rfqID, quoteID, sport string, tickers []string) error {
	amount, _ := re.rdb.Get(ctx, reserveKey(rfqID)).Int64()
	if amount <= 0 {
		meta := re.loadReserveMeta(ctx, rfqID)
		amount = meta.Amount
		if sport == "" {
			sport = meta.Sport
		}
		if len(tickers) == 0 {
			tickers = meta.Tickers
		}
	}

	keys := []string{
		reserveKey(rfqID),
		fmt.Sprintf("exposure:sport:%s", sport),
		"exposure:daily:total",
		pendingSportKey(sport),
		pendingDailyKey(),
	}
	for _, t := range tickers {
		keys = append(keys, fmt.Sprintf("exposure:leg:%s", t))
	}
	for _, t := range tickers {
		keys = append(keys, pendingLegKey(t))
	}
	committed, err := commitReserveScript.Run(ctx, re.rdb, keys, len(tickers)).Int64()
	if err != nil {
		return err
	}
	if committed == 0 {
		return nil
	}

	re.rdb.Del(ctx, reserveMetaKey(rfqID))
	if amount <= 0 {
		amount, _ = re.rdb.Get(ctx, fmt.Sprintf("fill:risk:%s", quoteID)).Int64()
	}
	re.recordFillMetadata(ctx, quoteID, sport, tickers, amount)
	re.log.Info("reservation committed to exposure", "rfq_id", rfqID, "quote_id", quoteID, "sport", sport, "payout_risk", amount)
	return nil
}

func (re *RiskEngine) recordFillMetadata(ctx context.Context, quoteID, sport string, tickers []string, payoutRiskCents int64) {
	if quoteID == "" || payoutRiskCents <= 0 {
		return
	}

	pipe := re.rdb.Pipeline()
	pipe.Set(ctx, fmt.Sprintf("fill:risk:%s", quoteID), payoutRiskCents, 0)
	pipe.Set(ctx, fmt.Sprintf("fill:sport:%s", quoteID), sport, 0)

	legSetKey := fmt.Sprintf("fill:legs:%s", quoteID)
	for _, ticker := range tickers {
		pipe.Set(ctx, fmt.Sprintf("risk:meta:leg_sport:%s", ticker), sport, 0)
		pipe.SAdd(ctx, legSetKey, ticker)
		pipe.SAdd(ctx, fmt.Sprintf("ticker:fills:%s", ticker), quoteID)
	}
	_, _ = pipe.Exec(ctx)
}
