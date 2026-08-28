package bot

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"sync"
	"time"

	"rfqbot/internal/config"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
)

type RiskEngine struct {
	cfg *config.Config
	log *slog.Logger
	rdb *redis.Client
	db  *pgxpool.Pool

	limitsMu  sync.RWMutex
	configMap map[string]string
}

func NewRiskEngine(cfg *config.Config, log *slog.Logger, rdb *redis.Client, db *pgxpool.Pool) *RiskEngine {
	re := &RiskEngine{
		cfg: cfg,
		log: log,
		rdb: rdb,
		db:  db,
	}
	// Load initial config from database
	re.loadLimits(context.Background())

	// Start background polling
	go re.pollLimitsLoop(context.Background())

	return re
}

func (re *RiskEngine) loadLimits(ctx context.Context) {
	if re.db == nil {
		return
	}

	rows, err := re.db.Query(ctx, "SELECT key, value FROM bot_config")
	if err != nil {
		re.log.Error("failed to query bot_config from postgres", "err", err)
		return
	}
	defer rows.Close()

	newMap := make(map[string]string)
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err == nil {
			newMap[k] = v
			// Mirror config key to Redis to ensure Redis is self-healing from Postgres!
			if re.rdb != nil {
				if err := re.rdb.Set(ctx, k, v, 0).Err(); err != nil {
					re.log.Error("failed to mirror config key to Redis", "key", k, "err", err)
				}
			}
		}
	}

	re.limitsMu.Lock()
	re.configMap = newMap
	re.limitsMu.Unlock()
}

func (re *RiskEngine) pollLimitsLoop(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Second)
	reconcileTicker := time.NewTicker(2 * time.Minute)
	defer ticker.Stop()
	defer reconcileTicker.Stop()

	re.ReconcileOrphanedPending(ctx)
	re.RebuildExposureFromActiveFills(ctx)

	for {
		select {
		case <-ticker.C:
			re.loadLimits(ctx)
		case <-reconcileTicker.C:
			re.ReconcileOrphanedPending(ctx)
			re.RebuildExposureFromActiveFills(ctx)
		case <-ctx.Done():
			return
		}
	}
}

func (re *RiskEngine) getConfigInt64(key string, defaultValue int64) int64 {
	re.limitsMu.RLock()
	defer re.limitsMu.RUnlock()
	if re.configMap == nil {
		return defaultValue
	}
	valStr, ok := re.configMap[key]
	if !ok {
		return defaultValue
	}
	if val, err := strconv.ParseInt(valStr, 10, 64); err == nil {
		return val
	}
	return defaultValue
}

// CheckLimits returns true if the trade is within exposure limits.
func (re *RiskEngine) CheckLimits(ctx context.Context, sport string, tickers []string, payoutRiskCents int64) (bool, string) {
	// 1. Global Halt (kept in Redis for sub-millisecond propagation)
	halt, _ := re.rdb.Get(ctx, "circuit:global").Result()
	if halt == "HALT" {
		return false, "global_halt"
	}

	// 2. Sport-level limit
	sportKey := fmt.Sprintf("exposure:sport:%s", sport)
	sportExp, _ := re.rdb.Get(ctx, sportKey).Int64()
	
	// Fetch limit from local config map populated from Postgres
	sportLimitKey := fmt.Sprintf("config:limit:sport:%s", sport)
	sportLimit := re.getConfigInt64(sportLimitKey, -1)
	if sportLimit == -1 {
		sportLimit = re.getConfigInt64("config:limit:sport", 0)
	}

	if sportExp+payoutRiskCents > sportLimit {
		return false, fmt.Sprintf("sport_exposure_limit:%s", sport)
	}

	// 3. Leg-level limits
	// Fetch leg limit from local config map populated from Postgres
	legLimit := re.getConfigInt64("config:limit:leg", 0)

	for _, ticker := range tickers {
		legKey := fmt.Sprintf("exposure:leg:%s", ticker)
		legExp, _ := re.rdb.Get(ctx, legKey).Int64()
		if legExp+payoutRiskCents > legLimit {
			return false, fmt.Sprintf("leg_exposure_limit:%s", ticker)
		}

		// Check leg circuit breaker (kept in Redis for sub-millisecond propagation)
		blocked, _ := re.rdb.Get(ctx, fmt.Sprintf("circuit:leg:%s", ticker)).Result()
		if blocked == "BLOCKED" {
			return false, fmt.Sprintf("leg_blocked:%s", ticker)
		}
	}

	// 4. Total Daily Limit
	// Fetch daily limit from local config map populated from Postgres
	dailyLimit := re.getConfigInt64("config:limit:daily", 0)
	totalExp, _ := re.rdb.Get(ctx, "exposure:daily:total").Int64()

	if totalExp+payoutRiskCents > dailyLimit {
		return false, "total_exposure_limit"
	}

	return true, ""
}

// GetVig implements pricing.VigProvider
func (re *RiskEngine) GetVig(ctx context.Context, legCount int) int {
	key := fmt.Sprintf("config:vig:leg:%d", legCount)
	return int(re.getConfigInt64(key, 0))
}

// RecordFill atomically increments exposure for a filled trade.
func (re *RiskEngine) RecordFill(ctx context.Context, quoteID string, sport string, tickers []string, payoutRiskCents int64) error {
	pipe := re.rdb.Pipeline()

	// Increment sport exposure
	pipe.IncrBy(ctx, fmt.Sprintf("exposure:sport:%s", sport), payoutRiskCents)

	// Increment daily total
	pipe.IncrBy(ctx, "exposure:daily:total", payoutRiskCents)
	pipe.Incr(ctx, "version:exposure") // OCC version increment

	// Store parlay level tracking keys
	pipe.Set(ctx, fmt.Sprintf("fill:risk:%s", quoteID), payoutRiskCents, 0)
	pipe.Set(ctx, fmt.Sprintf("fill:sport:%s", quoteID), sport, 0)

	legSetKey := fmt.Sprintf("fill:legs:%s", quoteID)

	// Increment each leg exposure and store metadata for cleanup
	for _, ticker := range tickers {
		pipe.IncrBy(ctx, fmt.Sprintf("exposure:leg:%s", ticker), payoutRiskCents)
		// Store sport mapping so we know which sport to clear when this ticker settles
		pipe.Set(ctx, fmt.Sprintf("risk:meta:leg_sport:%s", ticker), sport, 0)

		// Track active legs for this fill/quote
		pipe.SAdd(ctx, legSetKey, ticker)
		// Map this ticker back to the quote ID
		pipe.SAdd(ctx, fmt.Sprintf("ticker:fills:%s", ticker), quoteID)
	}

	_, err := pipe.Exec(ctx)
	if err != nil {
		return fmt.Errorf("pipeline exec: %w", err)
	}

	re.log.Info("exposure updated", "quote_id", quoteID, "sport", sport, "payout_risk", payoutRiskCents, "leg_count", len(tickers))
	return nil
}

// RecordSettlement decrements exposure when a market settles.
func (re *RiskEngine) RecordSettlement(ctx context.Context, sport string, tickers []string, payoutRiskCents int64) error {
	pipe := re.rdb.Pipeline()

	pipe.DecrBy(ctx, fmt.Sprintf("exposure:sport:%s", sport), payoutRiskCents)
	pipe.DecrBy(ctx, "exposure:daily:total", payoutRiskCents)
	pipe.Incr(ctx, "version:exposure") // OCC version increment
	for _, ticker := range tickers {
		pipe.DecrBy(ctx, fmt.Sprintf("exposure:leg:%s", ticker), payoutRiskCents)
	}

	_, err := pipe.Exec(ctx)
	return err
}

// ClearLegExposure releases the risk budget (Leg, Sport, and Total) when a market ends.
func (re *RiskEngine) ClearLegExposure(ctx context.Context, ticker string) error {
	legKey := fmt.Sprintf("exposure:leg:%s", ticker)
	metaKey := fmt.Sprintf("risk:meta:leg_sport:%s", ticker)

	// 1. Fetch current exposure and sport
	cents, _ := re.rdb.Get(ctx, legKey).Int64()
	// BUG FIX: Removed early return if cents <= 0, because we still need to
	// clean up the parlay sets and release global exposure if this leg settles.

	// 2. Find all parlay quote IDs that used this ticker
	tickerFillsKey := fmt.Sprintf("ticker:fills:%s", ticker)
	quoteIDs, _ := re.rdb.SMembers(ctx, tickerFillsKey).Result()

	pipe := re.rdb.Pipeline()

	for _, qid := range quoteIDs {
		legSetKey := fmt.Sprintf("fill:legs:%s", qid)

		// Remove this leg from the parlay's active set
		re.rdb.SRem(ctx, legSetKey, ticker)

		// Check if that was the last leg of the parlay
		remaining, err := re.rdb.SCard(ctx, legSetKey).Result()
		if err == nil && remaining == 0 {
			// This parlay is fully settled! Release its exposure
			riskKey := fmt.Sprintf("fill:risk:%s", qid)
			centsVal, _ := re.rdb.Get(ctx, riskKey).Int64()
			sportKey := fmt.Sprintf("fill:sport:%s", qid)
			sportVal, _ := re.rdb.Get(ctx, sportKey).Result()

			if centsVal > 0 {
				pipe.DecrBy(ctx, "exposure:daily:total", centsVal)
				pipe.Incr(ctx, "version:exposure") // OCC version increment
				if sportVal != "" {
					pipe.DecrBy(ctx, fmt.Sprintf("exposure:sport:%s", sportVal), centsVal)
				}
			}

			// Cleanup parlay keys
			pipe.Del(ctx, riskKey)
			pipe.Del(ctx, legSetKey)
			pipe.Del(ctx, sportKey)
		}
	}

	// Remove leg keys and clean up ticker mappings
	pipe.Del(ctx, legKey)
	pipe.Del(ctx, metaKey)
	pipe.Del(ctx, tickerFillsKey)

	_, err := pipe.Exec(ctx)
	if err == nil {
		re.log.Info("exposure released (settlement)", "ticker", ticker, "amount_cents", cents)
	}
	return err
}

// DecrementGlobalExposure reduces sport and daily totals.
// Used when a market settles to release broader risk budget.
func (re *RiskEngine) DecrementGlobalExposure(ctx context.Context, sport string, payoutRiskCents int64) error {
	if payoutRiskCents <= 0 {
		return nil
	}
	pipe := re.rdb.Pipeline()
	pipe.DecrBy(ctx, fmt.Sprintf("exposure:sport:%s", sport), payoutRiskCents)
	pipe.DecrBy(ctx, "exposure:daily:total", payoutRiskCents)
	pipe.Incr(ctx, "version:exposure") // OCC version increment
	_, err := pipe.Exec(ctx)
	if err == nil {
		re.log.Info("global exposure released", "sport", sport, "amount_cents", payoutRiskCents)
	}
	return err
}

func getInt64(val string) int64 {
	i, _ := strconv.ParseInt(val, 10, 64)
	return i
}

// RebuildExposureFromActiveFills recalculates total exposure from active fill keys
// using Optimistic Concurrency Control (OCC) to ensure atomic, HFT-safe updates.
func (re *RiskEngine) RebuildExposureFromActiveFills(ctx context.Context) {
	// 1. Snapshot the OCC version before we start scanning
	currentVersion, _ := re.rdb.Get(ctx, "version:exposure").Int64()

	// 2. Scan Redis for all active parlay fills
	var expectedTotal int64
	resIter := re.rdb.Scan(ctx, 0, "fill:risk:*", 1000).Iterator()
	for resIter.Next(ctx) {
		amount, _ := re.rdb.Get(ctx, resIter.Val()).Int64()
		if amount > 0 {
			expectedTotal += amount
		}
	}

	// 3. Compare with current running total
	currentTotal, _ := re.rdb.Get(ctx, "exposure:daily:total").Int64()
	if currentTotal == expectedTotal {
		return // Everything is perfectly in sync!
	}

	// 4. Mismatch detected! Attempt an atomic OCC rebuild.
	// The Lua script will only apply the fix if the version has not changed.
	keys := []string{} // No keys needed for this script, we pass via ARGV
	res, err := forceRebuildExposureScript.Run(ctx, re.rdb, keys, currentVersion, expectedTotal).Int64()
	
	if err != nil {
		re.log.Error("failed to run OCC rebuild script", "err", err)
		return
	}

	if res == 1 {
		re.log.Warn("exposure mismatch detected and successfully auto-healed", 
			"old_total", currentTotal, 
			"new_total", expectedTotal,
			"occ_version", currentVersion)
	} else {
		re.log.Debug("exposure mismatch detected but OCC version changed during scan — skipping rebuild (likely a hot path trade just occurred)")
	}
}
