package bot

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"rfqbot/internal/pricing"

	"github.com/redis/go-redis/v9"
)

// quoteTracker remembers quote IDs we submitted so we only confirm our own fills.
type quoteTracker struct {
	rdb *redis.Client
}

func newQuoteTracker(rdb *redis.Client) *quoteTracker {
	return &quoteTracker{rdb: rdb}
}

func (t *quoteTracker) add(id string) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	t.rdb.Set(ctx, fmt.Sprintf("quote:active:%s", id), time.Now().Format(time.RFC3339), 2*time.Hour)
}

func (t *quoteTracker) owns(id string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	exists, _ := t.rdb.Exists(ctx, fmt.Sprintf("quote:active:%s", id)).Result()
	return exists > 0
}

func (t *quoteTracker) popOwnership(id string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	deleted, _ := t.rdb.Del(ctx, fmt.Sprintf("quote:active:%s", id)).Result()
	return deleted > 0
}

func (t *quoteTracker) remove(id string) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	t.rdb.Del(ctx, fmt.Sprintf("quote:active:%s", id))
}

func (t *quoteTracker) Prune(olderThan time.Duration) {}

func (t *quoteTracker) Count() int {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	iter := t.rdb.Scan(ctx, 0, "quote:active:*", 0).Iterator()
	count := 0
	for iter.Next(ctx) {
		count++
	}
	return count
}

type trackedRFQ struct {
	RFQ          pricing.RFQInput `json:"rfq"`
	CreatedAt    time.Time        `json:"created_at"`
	LastQuotedAt time.Time        `json:"last_quoted_at"`
	LastYesBid   string           `json:"last_yes_bid"`
}

type activeRFQTracker struct {
	rdb *redis.Client
}

func newActiveRFQTracker(rdb *redis.Client) *activeRFQTracker {
	return &activeRFQTracker{rdb: rdb}
}

// tryAcquireProcessing prevents duplicate concurrent handlers for the same RFQ ID.
func (t *activeRFQTracker) tryAcquireProcessing(ctx context.Context, rfqID string) bool {
	ok, err := t.rdb.SetNX(ctx, processingKey(rfqID), "1", 2*time.Minute).Result()
	return err == nil && ok
}

func (t *activeRFQTracker) releaseProcessing(ctx context.Context, rfqID string) {
	t.rdb.Del(ctx, processingKey(rfqID))
}

func (t *activeRFQTracker) addOrUpdate(ctx context.Context, rfq pricing.RFQInput, lastYesBid string) {
	createdAt := time.Now()
	if existingJSON, err := t.rdb.HGet(ctx, activeRFQsKey, rfq.ID).Result(); err == nil {
		var existing trackedRFQ
		if err := json.Unmarshal([]byte(existingJSON), &existing); err == nil {
			createdAt = existing.CreatedAt
		}
	}

	tr := trackedRFQ{
		RFQ:          rfq,
		CreatedAt:    createdAt,
		LastQuotedAt: time.Now(),
		LastYesBid:   lastYesBid,
	}

	data, _ := json.Marshal(tr)
	t.rdb.HSet(ctx, activeRFQsKey, rfq.ID, string(data))
}

// TryLockForRequote uses atomic Redis SET NX for requote concurrency + throttle.
func (t *activeRFQTracker) TryLockForRequote(ctx context.Context, id string) bool {
	throttle, err := t.rdb.Get(ctx, requoteThrottleKey(id)).Result()
	if err == nil && throttle != "" {
		if last, parseErr := time.Parse(time.RFC3339Nano, throttle); parseErr == nil {
			if time.Since(last) < 500*time.Millisecond {
				return false
			}
		}
	}

	ok, err := t.rdb.SetNX(ctx, requoteLockKey(id), "1", 15*time.Second).Result()
	return err == nil && ok
}

func (t *activeRFQTracker) ReleaseLock(ctx context.Context, id string) {
	t.rdb.Del(ctx, requoteLockKey(id))
}

func (t *activeRFQTracker) markRequoted(ctx context.Context, id string) {
	t.rdb.Set(ctx, requoteThrottleKey(id), time.Now().Format(time.RFC3339Nano), 5*time.Minute)
	t.rdb.Del(ctx, requoteLockKey(id))
}

func (t *activeRFQTracker) remove(ctx context.Context, id string) bool {
	deleted, _ := t.rdb.HDel(ctx, activeRFQsKey, id).Result()
	return deleted > 0
}

func (t *activeRFQTracker) Get(id string) (pricing.RFQInput, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	val, err := t.rdb.HGet(ctx, activeRFQsKey, id).Result()
	if err != nil {
		return pricing.RFQInput{}, false
	}
	var tr trackedRFQ
	if err := json.Unmarshal([]byte(val), &tr); err != nil {
		return pricing.RFQInput{}, false
	}
	return tr.RFQ, true
}

func (t *activeRFQTracker) getAffectedRFQs(ticker string) []trackedRFQ {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	all, err := t.rdb.HVals(ctx, activeRFQsKey).Result()
	if err != nil {
		return nil
	}

	var affected []trackedRFQ
	for _, val := range all {
		var tr trackedRFQ
		if err := json.Unmarshal([]byte(val), &tr); err != nil {
			continue
		}

		isAffected := tr.RFQ.MarketTicker == ticker
		if !isAffected {
			for _, leg := range tr.RFQ.MVESelectedLegs {
				if leg.MarketTicker == ticker {
					isAffected = true
					break
				}
			}
		}
		if isAffected {
			affected = append(affected, tr)
		}
	}
	return affected
}

// PruneStale removes expired RFQs from the active map and returns them so callers
// can release any matching pending exposure reservations.
func (t *activeRFQTracker) PruneStale(maxAge time.Duration) []trackedRFQ {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	all, err := t.rdb.HGetAll(ctx, activeRFQsKey).Result()
	if err != nil {
		return nil
	}

	var stale []trackedRFQ
	now := time.Now()
	for id, val := range all {
		var tr trackedRFQ
		if err := json.Unmarshal([]byte(val), &tr); err != nil {
			continue
		}
		if now.Sub(tr.CreatedAt) > maxAge {
			t.rdb.HDel(ctx, activeRFQsKey, id)
			tr.RFQ.ID = id
			stale = append(stale, tr)
		}
	}
	return stale
}

func (t *activeRFQTracker) RemoveByTicker(ctx context.Context, ticker string) {
	all, err := t.rdb.HGetAll(ctx, activeRFQsKey).Result()
	if err != nil {
		return
	}

	for id, val := range all {
		var tr trackedRFQ
		if err := json.Unmarshal([]byte(val), &tr); err == nil {
			isAffected := tr.RFQ.MarketTicker == ticker
			if !isAffected {
				for _, leg := range tr.RFQ.MVESelectedLegs {
					if leg.MarketTicker == ticker {
						isAffected = true
						break
					}
				}
			}
			if isAffected {
				t.rdb.HDel(ctx, activeRFQsKey, id)
			}
		}
	}
}

func (t *activeRFQTracker) Count() int {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	count, _ := t.rdb.HLen(ctx, activeRFQsKey).Result()
	return int(count)
}
