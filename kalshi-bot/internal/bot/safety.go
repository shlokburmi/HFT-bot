package bot

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

// IsBenignQuoteError returns true for expected API rejections that should not
// trip the global safety halt (e.g. quoting an RFQ that already expired).
func IsBenignQuoteError(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "quote_timed_out") ||
		strings.Contains(msg, "rfq_not_found") ||
		strings.Contains(msg, "rfq_deleted") ||
		strings.Contains(msg, "already quoted") ||
		strings.Contains(msg, "context canceled") ||
		strings.Contains(msg, "context deadline exceeded") ||
		strings.Contains(msg, "rfq_closed") ||
		strings.Contains(msg, "rfq closed") ||
		strings.Contains(msg, "status 409")
}

type SafetyMonitor struct {
	log           *slog.Logger
	rdb           *redis.Client
	mu            sync.Mutex
	errorCount    int
	lastErrorTime time.Time
	lastLatencyMS float64
}

func NewSafetyMonitor(log *slog.Logger, rdb *redis.Client) *SafetyMonitor {
	return &SafetyMonitor{
		log: log,
		rdb: rdb,
	}
}

// RecordError tracks exchange rejections.
func (s *SafetyMonitor) RecordError(ctx context.Context, err error) {
	if IsBenignQuoteError(err) {
		s.log.Debug("safety: benign quote error ignored", "err", err)
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now()
	// Reset counter if last error was more than 1 minute ago (as per 1.md Section 8.2)
	if now.Sub(s.lastErrorTime) > 1*time.Minute {
		s.errorCount = 0
	}

	s.errorCount++
	s.lastErrorTime = now

	s.log.Warn("safety: error recorded", "count", s.errorCount, "err", err)

	// Threshold: 5 errors in 1 minute
	if s.errorCount >= 5 {
		s.TriggerHalt(ctx, fmt.Sprintf("high_error_rate:%d_errors_in_1min", s.errorCount))
	}
}

// RecordLatency tracks pricing speed.
func (s *SafetyMonitor) RecordLatency(ctx context.Context, latencyMS float64) {
	s.mu.Lock()
	s.lastLatencyMS = latencyMS
	s.mu.Unlock()

	if latencyMS > 500 {
		s.log.Warn("safety: high latency detected", "latency_ms", latencyMS)
		// If it's > 1.0s, halt immediately (as per 4.md Section 4.2)
		if latencyMS > 1000 {
			s.TriggerHalt(ctx, fmt.Sprintf("critical_latency:%.2fms", latencyMS))
		}
	}
}

// TriggerHalt sets the global circuit breaker in Redis.
func (s *SafetyMonitor) TriggerHalt(ctx context.Context, reason string) {
	s.log.Error("!!! SAFETY HALT TRIGGERED !!!", "reason", reason)
	
	// Use a detached background context to ensure the Redis writes succeed
	// even if the calling request context (ctx) has been cancelled or timed out.
	writeCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	// Set the global halt flag in Redis persistently (no auto-resume)
	err := s.rdb.Set(writeCtx, "circuit:global", "HALT", 0).Err()
	if err != nil {
		s.log.Error("failed to set global halt in redis", "err", err)
	}

	// Also log a specific event key for observability
	s.rdb.Set(writeCtx, "safety:last_halt_reason", reason, 24*time.Hour)
}
func (s *SafetyMonitor) GetStatus() (int, time.Time, float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.errorCount, s.lastErrorTime, s.lastLatencyMS
}

// Reset clears the error count and last error time when operations resume.
func (s *SafetyMonitor) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.errorCount = 0
	s.lastErrorTime = time.Time{}
}
