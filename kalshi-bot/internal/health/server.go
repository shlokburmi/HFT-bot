package health

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"rfqbot/internal/db"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
)

type Server struct {
	rdb         *redis.Client
	db          *pgxpool.Pool
	dbLogger    *db.Logger
	eng         StatsProvider
	safety      SafetyMonitor
	startTime   time.Time
	secret      string
	maxOpenRFQs int

	// Phase 2: Background Coalesced Balance Poller
	mu             sync.RWMutex
	lastBalance    int64
	lastBalanceErr error
	balanceFetched bool

	// Phase 3: SSE PubSub Channel Broker
	subMu       sync.Mutex
	subscribers map[clientChan]bool
}

type clientChan chan struct{}

type StatsProvider interface {
	GetStats() map[string]int
	GetBalance(ctx context.Context) (int64, error)
}

type SafetyMonitor interface {
	GetStatus() (int, time.Time, float64)
	Reset()
}

// NewServer initializes a new Health Server with full system visibility.
func NewServer(rdb *redis.Client, db *pgxpool.Pool, dbLogger *db.Logger, eng StatsProvider, safety SafetyMonitor, secret string, maxOpenRFQs int) *Server {
	srv := &Server{
		rdb:         rdb,
		db:          db,
		dbLogger:    dbLogger,
		eng:         eng,
		safety:      safety,
		startTime:   time.Now(),
		secret:      secret,
		maxOpenRFQs: maxOpenRFQs,
		subscribers: make(map[clientChan]bool),
	}

	// Register DB update listener to trigger UI state updates instantly
	if dbLogger != nil {
		dbLogger.OnUpdate(func() {
			srv.TriggerUpdate()
		})
	}

	return srv
}

func (s *Server) registerClient() clientChan {
	s.subMu.Lock()
	defer s.subMu.Unlock()

	ch := make(clientChan, 1)
	if s.subscribers == nil {
		s.subscribers = make(map[clientChan]bool)
	}
	s.subscribers[ch] = true
	return ch
}

func (s *Server) deregisterClient(ch clientChan) {
	s.subMu.Lock()
	defer s.subMu.Unlock()

	delete(s.subscribers, ch)
	close(ch)
}

// TriggerUpdate notifies all active dashboard clients that a state change happened.
func (s *Server) TriggerUpdate() {
	s.subMu.Lock()
	defer s.subMu.Unlock()

	for ch := range s.subscribers {
		select {
		case ch <- struct{}{}:
		default:
			// Buffer full, skip to avoid blocking the engine/worker
		}
	}
}

// Start boots up the background polling loop for the balance to keep REST calls coalesced and throttled.
func (s *Server) Start(ctx context.Context) {
	go func() {
		// Poll once immediately at start
		s.pollBalance(ctx)

		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()

		for {
			select {
			case <-ticker.C:
				s.pollBalance(ctx)
			case <-ctx.Done():
				return
			}
		}
	}()
}

func (s *Server) pollBalance(ctx context.Context) {
	val, err := s.eng.GetBalance(ctx)

	s.mu.Lock()
	s.lastBalance = val
	s.lastBalanceErr = err
	s.balanceFetched = true
	s.mu.Unlock()

	if err != nil {
		slog.Error("health: background balance poll failed", "err", err)
	}

	// Trigger SSE update since balance changed
	s.TriggerUpdate()
}

// WithCORS sets up appropriate Cross-Origin Resource Sharing headers for cross-origin/Vercel support.
func (s *Server) WithCORS(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		allowedOrigin := os.Getenv("ALLOWED_ORIGIN")
		if allowedOrigin != "" {
			w.Header().Set("Access-Control-Allow-Origin", allowedOrigin)
			w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")

			if r.Method == "OPTIONS" {
				w.WriteHeader(http.StatusOK)
				return
			}
		}

		next.ServeHTTP(w, r)
	}
}

// WithAuth is a middleware that checks for the INTERNAL_SHARED_SECRET in the Authorization header.
func (s *Server) WithAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.secret == "" {
			// If no secret is configured, allow all (for development/backward compatibility)
			// But in production this should be set.
			next.ServeHTTP(w, r)
			return
		}

		authHeader := r.Header.Get("Authorization")
		if authHeader != "Bearer "+s.secret {
			http.Error(w, "Unauthorized: Invalid or missing internal secret", http.StatusUnauthorized)
			return
		}

		next.ServeHTTP(w, r)
	}
}

// Response defines the JSON payload for the health check.
type Response struct {
	Status               string         `json:"status"`
	UptimeSeconds        int64          `json:"uptime_seconds"`
	RealizedPnLCents     int64          `json:"realized_pnl_cents"`
	CircuitBreakers      map[string]any `json:"circuit_breakers"`
	Capacity             map[string]any `json:"capacity"`
	ExposureCents        map[string]any `json:"exposure_cents"`
	PendingExposureCents map[string]any `json:"pending_exposure_cents"`
	Trackers             map[string]int `json:"trackers"`
	Safety               map[string]any `json:"safety"`
	Postgres             string         `json:"postgres"`
	MemoryMB             uint64         `json:"memory_mb"`
	ExternalBalanceCents *int64         `json:"external_balance_cents"`
}

// HandleHealth provides a snapshot of the bot's state using a Redis pipeline.
func (s *Server) HandleHealth(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()

	pnl, _ := s.dbLogger.GetInternalBalance(ctx)

	s.mu.RLock()
	balance := s.lastBalance
	balErr := s.lastBalanceErr
	fetched := s.balanceFetched
	s.mu.RUnlock()

	var extBalPtr *int64
	status := "OK"
	if fetched {
		if balErr == nil {
			extBalPtr = &balance
		} else {
			status = "DEGRADED (Balance API Error)"
		}
	} else {
		status = "STARTING"
	}

	resp := Response{
		Status:               status,
		UptimeSeconds:        int64(time.Since(s.startTime).Seconds()),
		RealizedPnLCents:     pnl,
		ExternalBalanceCents: extBalPtr,
		CircuitBreakers: map[string]any{
			"global_halt":      false,
			"throttled_sports": []string{},
		},
		Capacity: map[string]any{
			"max_allowed": s.maxOpenRFQs,
		},
		ExposureCents:        make(map[string]any),
		PendingExposureCents: make(map[string]any),
	}

	w.Header().Set("Content-Type", "application/json")

	// Avoid panicking if Redis is nil (for tests/degraded mode)
	if s.rdb == nil {
		resp.Status = "DEGRADED (No Redis Engine)"
		json.NewEncoder(w).Encode(resp)
		return
	}

	// Fetch all stats atomically via Pipeline
	pipe := s.rdb.Pipeline()

	globalHaltCmd := pipe.Get(ctx, "circuit:global")
	rfqCountCmd := pipe.HLen(ctx, "rfq:active:map")
	expTotalCmd := pipe.Get(ctx, "exposure:daily:total")
	pendingExpTotalCmd := pipe.Get(ctx, "exposure:pending:daily:total")

	// Execute pipeline. We ignore the error here because a missing key returns redis.Nil,
	// which is expected (means zero exposure or no circuit breaker).
	_, err := pipe.Exec(ctx)
	if err != nil && err != redis.Nil {
		resp.Status = "DEGRADED (Redis Error)"
	}

	// Parse Circuit Breakers
	if globalHaltCmd.Val() == "HALT" {
		resp.CircuitBreakers["global_halt"] = true
	}

	// Dynamically scan for all throttled sports in Redis
	var throttled []string
	circuitKeys, err := s.rdb.Keys(ctx, "circuit:sport:*").Result()
	if err == nil {
		for _, key := range circuitKeys {
			sportName := strings.TrimPrefix(key, "circuit:sport:")
			status, err := s.rdb.Get(ctx, key).Result()
			if err == nil && status == "THROTTLED" {
				throttled = append(throttled, strings.ToUpper(sportName))
			}
		}
	}
	resp.CircuitBreakers["throttled_sports"] = throttled

	// Parse Capacity
	openRFQs := int(rfqCountCmd.Val())
	resp.Capacity["open_rfq_count"] = openRFQs

	// Parse Exposures
	expTotal, _ := strconv.Atoi(expTotalCmd.Val())
	resp.ExposureCents["daily_total"] = expTotal

	pendingExpTotal, _ := strconv.Atoi(pendingExpTotalCmd.Val())
	resp.PendingExposureCents["daily_total"] = pendingExpTotal

	// Dynamically scan for all sport keys in Redis to ensure all sports are covered!
	sportKeys, err := s.rdb.Keys(ctx, "exposure:sport:*").Result()
	if err == nil {
		for _, key := range sportKeys {
			sportName := strings.TrimPrefix(key, "exposure:sport:")
			valStr, err := s.rdb.Get(ctx, key).Result()
			if err == nil {
				val, _ := strconv.Atoi(valStr)
				resp.ExposureCents[strings.ToLower(sportName)] = val
			}
		}
	}

	// Dynamically scan for all pending sport keys in Redis to track pending exposure leaks!
	pendingSportKeys, err := s.rdb.Keys(ctx, "exposure:pending:sport:*").Result()
	if err == nil {
		for _, key := range pendingSportKeys {
			sportName := strings.TrimPrefix(key, "exposure:pending:sport:")
			valStr, err := s.rdb.Get(ctx, key).Result()
			if err == nil {
				val, _ := strconv.Atoi(valStr)
				resp.PendingExposureCents[strings.ToLower(sportName)] = val
			}
		}
	}

	// Internal Trackers
	resp.Trackers = s.eng.GetStats()

	// Memory Stats
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	resp.MemoryMB = m.Alloc / 1024 / 1024

	// Safety Monitor
	errCount, lastErr, latency := s.safety.GetStatus()
	resp.Safety = map[string]any{
		"error_count":     errCount,
		"last_error_time": lastErr,
		"ws_latency_ms":   latency,
	}

	// Postgres Health
	if err := s.db.Ping(ctx); err != nil {
		resp.Postgres = "DISCONNECTED"
		resp.Status = "DEGRADED (Postgres Error)"
	} else {
		resp.Postgres = "CONNECTED"
	}

	if err := json.NewEncoder(w).Encode(resp); err != nil {
		http.Error(w, "Failed to encode response", http.StatusInternalServerError)
	}
}

func (s *Server) fetchHealthData(ctx context.Context) Response {
	pnl, _ := s.dbLogger.GetInternalBalance(ctx)

	s.mu.RLock()
	balance := s.lastBalance
	balErr := s.lastBalanceErr
	fetched := s.balanceFetched
	s.mu.RUnlock()

	var extBalPtr *int64
	status := "OK"
	if fetched {
		if balErr == nil {
			extBalPtr = &balance
		} else {
			status = "DEGRADED (Balance API Error)"
		}
	} else {
		status = "STARTING"
	}

	resp := Response{
		Status:               status,
		UptimeSeconds:        int64(time.Since(s.startTime).Seconds()),
		RealizedPnLCents:     pnl,
		ExternalBalanceCents: extBalPtr,
		CircuitBreakers: map[string]any{
			"global_halt":      false,
			"throttled_sports": []string{},
		},
		Capacity: map[string]any{
			"max_allowed": s.maxOpenRFQs,
		},
		ExposureCents:        make(map[string]any),
		PendingExposureCents: make(map[string]any),
	}

	if s.rdb == nil {
		resp.Status = "DEGRADED (No Redis Engine)"
		return resp
	}

	pipe := s.rdb.Pipeline()

	globalHaltCmd := pipe.Get(ctx, "circuit:global")
	rfqCountCmd := pipe.HLen(ctx, "rfq:active:map")
	expTotalCmd := pipe.Get(ctx, "exposure:daily:total")
	pendingExpTotalCmd := pipe.Get(ctx, "exposure:pending:daily:total")

	_, err := pipe.Exec(ctx)
	if err != nil && err != redis.Nil {
		resp.Status = "DEGRADED (Redis Error)"
	}

	if globalHaltCmd.Val() == "HALT" {
		resp.CircuitBreakers["global_halt"] = true
	}

	// Dynamically scan for all throttled sports in Redis
	var throttled []string
	circuitKeys, err := s.rdb.Keys(ctx, "circuit:sport:*").Result()
	if err == nil {
		for _, key := range circuitKeys {
			sportName := strings.TrimPrefix(key, "circuit:sport:")
			status, err := s.rdb.Get(ctx, key).Result()
			if err == nil && status == "THROTTLED" {
				throttled = append(throttled, strings.ToUpper(sportName))
			}
		}
	}
	resp.CircuitBreakers["throttled_sports"] = throttled

	openRFQs := int(rfqCountCmd.Val())
	resp.Capacity["open_rfq_count"] = openRFQs

	expTotal, _ := strconv.Atoi(expTotalCmd.Val())
	resp.ExposureCents["daily_total"] = expTotal

	pendingExpTotal, _ := strconv.Atoi(pendingExpTotalCmd.Val())
	resp.PendingExposureCents["daily_total"] = pendingExpTotal

	// Dynamically scan for all sport keys in Redis to ensure all sports are covered!
	sportKeys, err := s.rdb.Keys(ctx, "exposure:sport:*").Result()
	if err == nil {
		for _, key := range sportKeys {
			sportName := strings.TrimPrefix(key, "exposure:sport:")
			valStr, err := s.rdb.Get(ctx, key).Result()
			if err == nil {
				val, _ := strconv.Atoi(valStr)
				resp.ExposureCents[strings.ToLower(sportName)] = val
			}
		}
	}

	// Dynamically scan for all pending sport keys in Redis to track pending exposure leaks!
	pendingSportKeys, err := s.rdb.Keys(ctx, "exposure:pending:sport:*").Result()
	if err == nil {
		for _, key := range pendingSportKeys {
			sportName := strings.TrimPrefix(key, "exposure:pending:sport:")
			valStr, err := s.rdb.Get(ctx, key).Result()
			if err == nil {
				val, _ := strconv.Atoi(valStr)
				resp.PendingExposureCents[strings.ToLower(sportName)] = val
			}
		}
	}

	resp.Trackers = s.eng.GetStats()

	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	resp.MemoryMB = m.Alloc / 1024 / 1024

	errCount, lastErr, latency := s.safety.GetStatus()
	resp.Safety = map[string]any{
		"error_count":     errCount,
		"last_error_time": lastErr,
		"ws_latency_ms":   latency,
	}

	if err := s.db.Ping(ctx); err != nil {
		resp.Postgres = "DISCONNECTED"
		resp.Status = "DEGRADED (Postgres Error)"
	} else {
		resp.Postgres = "CONNECTED"
	}
	return resp
}

// HandleStream pushes stats and logs to the dashboard via SSE
func (s *Server) HandleStream(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "Streaming unsupported", http.StatusInternalServerError)
		return
	}

	// Register Client Subscriber
	updateChan := s.registerClient()
	defer s.deregisterClient(updateChan)

	// Keepalive heartbeat ticker to keep proxy/WAF connections alive
	heartbeat := time.NewTicker(30 * time.Second)
	defer heartbeat.Stop()

	// Coalescing/throttling ticker to cap update frequency and protect database CPU
	throttleTicker := time.NewTicker(200 * time.Millisecond)
	defer throttleTicker.Stop()

	var pendingUpdate bool

	// 1. Push initial state immediately so the dashboard populates instantly
	s.pushUpdate(w, flusher, r.Context())

	for {
		select {
		case <-r.Context().Done():
			return
		case <-updateChan:
			pendingUpdate = true
		case <-throttleTicker.C:
			if pendingUpdate {
				s.pushUpdate(w, flusher, r.Context())
				pendingUpdate = false
			}
		case <-heartbeat.C:
			// Send a lightweight keepalive event to keep the TCP socket open
			fmt.Fprintf(w, "event: keepalive\ndata: {}\n\n")
			flusher.Flush()
		}
	}
}

// pushUpdate is a helper to gather and send all SSE events in one flush
func (s *Server) pushUpdate(w http.ResponseWriter, flusher http.Flusher, ctx context.Context) {
	updateCtx, cancel := context.WithTimeout(ctx, 1*time.Second)
	defer cancel()

	// 1. Send Stats
	stats := s.fetchHealthData(updateCtx)
	statsJson, _ := json.Marshal(stats)
	fmt.Fprintf(w, "event: stats\ndata: %s\n\n", statsJson)

	// 2. Send Audit
	audit := s.fetchAuditData(updateCtx)
	auditJson, _ := json.Marshal(audit)
	fmt.Fprintf(w, "event: audit\ndata: %s\n\n", auditJson)

	// 3. Send Logs
	decisionLogs := s.fetchDecisionLogsData(updateCtx)
	logsJson, _ := json.Marshal(decisionLogs)
	fmt.Fprintf(w, "event: logs\ndata: %s\n\n", logsJson)

	// 4. Send Accept Events
	acceptEvents := s.fetchAcceptEventsData(updateCtx)
	acceptsJson, _ := json.Marshal(acceptEvents)
	fmt.Fprintf(w, "event: accepts\ndata: %s\n\n", acceptsJson)

	// 5. Send Analytics
	analytics := s.fetchAnalyticsData(updateCtx)
	analyticsJson, _ := json.Marshal(analytics)
	fmt.Fprintf(w, "event: analytics\ndata: %s\n\n", analyticsJson)

	// 6. Send Unsettled Trades
	unsettled := s.fetchUnsettledFillsData(updateCtx)
	unsettledJson, _ := json.Marshal(unsettled)
	fmt.Fprintf(w, "event: unsettled\ndata: %s\n\n", unsettledJson)

	// 7. Send Settled Trades
	settled := s.fetchSettledFillsData(updateCtx)
	settledJson, _ := json.Marshal(settled)
	fmt.Fprintf(w, "event: settled\ndata: %s\n\n", settledJson)

	flusher.Flush()
}

func (s *Server) fetchAuditData(ctx context.Context) []map[string]any {
	rows, err := s.db.Query(ctx, `
		SELECT 
			quote_id, quote_req_id, sport, contracts_fp, 
			accepted_side, cost_cents, max_payout_cents, COALESCE(confirmed_at, filled_at), legs
		FROM fill_log 
		ORDER BY COALESCE(confirmed_at, filled_at) DESC 
		LIMIT 50
	`)
	if err != nil {
		return nil
	}
	defer rows.Close()

	logs := make([]map[string]any, 0)
	for rows.Next() {
		var qid, qrid, sport, side string
		var contracts float64
		var cost, payout int64
		var confirmedAt *time.Time
		var legsRaw []byte

		if err := rows.Scan(&qid, &qrid, &sport, &contracts, &side, &cost, &payout, &confirmedAt, &legsRaw); err != nil {
			continue
		}

		var legs interface{}
		json.Unmarshal(legsRaw, &legs)

		logs = append(logs, map[string]any{
			"quote_id":         qid,
			"quote_req_id":     qrid,
			"sport":            sport,
			"contracts_fp":     contracts,
			"accepted_side":    side,
			"cost_cents":       cost,
			"max_payout_cents": payout,
			"confirmed_at":     confirmedAt,
			"legs":             legs,
		})
	}
	return logs
}

func (s *Server) fetchUnsettledFillsData(ctx context.Context) []map[string]any {
	rows, err := s.db.Query(ctx, `
		SELECT 
			f.quote_id, f.quote_req_id, f.sport, f.contracts_fp, 
			f.accepted_side, f.cost_cents, f.max_payout_cents, COALESCE(f.confirmed_at, f.filled_at), f.legs, f.market_ticker,
			q.latency_ms
		FROM fill_log f
		LEFT JOIN quote_log q ON f.quote_id = q.quote_id
		WHERE f.settled = false
		ORDER BY COALESCE(f.confirmed_at, f.filled_at) DESC
	`)
	if err != nil {
		return nil
	}
	defer rows.Close()

	logs := make([]map[string]any, 0)
	for rows.Next() {
		var qid, qrid, sport, side string
		var contracts float64
		var cost, payout int64
		var confirmedAt *time.Time
		var legsRaw []byte
		var marketTicker *string
		var latencyMS *float64

		if err := rows.Scan(&qid, &qrid, &sport, &contracts, &side, &cost, &payout, &confirmedAt, &legsRaw, &marketTicker, &latencyMS); err != nil {
			continue
		}

		var legs interface{}
		json.Unmarshal(legsRaw, &legs)

		logs = append(logs, map[string]any{
			"quote_id":         qid,
			"quote_req_id":     qrid,
			"sport":            sport,
			"contracts_fp":     contracts,
			"accepted_side":    side,
			"cost_cents":       cost,
			"max_payout_cents": payout,
			"confirmed_at":     confirmedAt,
			"legs":             legs,
			"market_ticker":    marketTicker,
			"latency_ms":       latencyMS,
		})
	}
	return logs
}

func (s *Server) fetchSettledFillsData(ctx context.Context) []map[string]any {
	rows, err := s.db.Query(ctx, `
		SELECT 
			f.quote_id, f.quote_req_id, f.sport, f.contracts_fp, 
			f.accepted_side, f.cost_cents, f.max_payout_cents, COALESCE(f.confirmed_at, f.filled_at), f.legs,
			f.market_result, COALESCE(f.pnl_cents, 0), f.market_ticker,
			q.latency_ms
		FROM fill_log f
		LEFT JOIN quote_log q ON f.quote_id = q.quote_id
		WHERE f.settled = true
		ORDER BY COALESCE(f.confirmed_at, f.filled_at) DESC
		LIMIT 1000
	`)
	if err != nil {
		return nil
	}
	defer rows.Close()

	logs := make([]map[string]any, 0)
	for rows.Next() {
		var qid, qrid, sport, side string
		var contracts float64
		var cost, payout int64
		var confirmedAt *time.Time
		var legsRaw []byte
		var marketResult *string
		var pnl int64
		var marketTicker *string
		var latencyMS *float64

		if err := rows.Scan(&qid, &qrid, &sport, &contracts, &side, &cost, &payout, &confirmedAt, &legsRaw, &marketResult, &pnl, &marketTicker, &latencyMS); err != nil {
			continue
		}

		var legs interface{}
		json.Unmarshal(legsRaw, &legs)

		logs = append(logs, map[string]any{
			"quote_id":         qid,
			"quote_req_id":     qrid,
			"sport":            sport,
			"contracts_fp":     contracts,
			"accepted_side":    side,
			"cost_cents":       cost,
			"max_payout_cents": payout,
			"confirmed_at":     confirmedAt,
			"legs":             legs,
			"market_result":    marketResult,
			"pnl_cents":        pnl,
			"market_ticker":    marketTicker,
			"latency_ms":       latencyMS,
		})
	}
	return logs
}

func (s *Server) fetchDecisionLogsData(ctx context.Context) []map[string]any {
	logs := make([]map[string]any, 0)
	rows, err := s.db.Query(ctx, `
		(
			SELECT 
				r.quote_req_id, r.sport, r.leg_count, r.quoted, r.skip_reason,
				q.quote_id, q.yes_price_cents, q.no_price_cents, q.latency_ms,
				r.received_at
			FROM rfq_log r
			LEFT JOIN quote_log q ON r.quote_req_id = q.quote_req_id
			WHERE r.quoted = true
			ORDER BY r.received_at DESC
			LIMIT 50
		)
		UNION ALL
		(
			SELECT 
				r.quote_req_id, r.sport, r.leg_count, r.quoted, r.skip_reason,
				q.quote_id, q.yes_price_cents, q.no_price_cents, q.latency_ms,
				r.received_at
			FROM rfq_log r
			LEFT JOIN quote_log q ON r.quote_req_id = q.quote_req_id
			WHERE r.quoted = false
			ORDER BY r.received_at DESC
			LIMIT 50
		)
		ORDER BY received_at DESC
	`)
	if err != nil {
		return logs
	}
	defer rows.Close()

	for rows.Next() {
		var qrid, sport string
		var legCount int
		var quoted bool
		var skipReason *string
		var qid *string
		var yes, no *int
		var latency *float64
		var receivedAt time.Time

		if err := rows.Scan(&qrid, &sport, &legCount, &quoted, &skipReason, &qid, &yes, &no, &latency, &receivedAt); err != nil {
			continue
		}

		logs = append(logs, map[string]any{
			"rfq_id":      qrid,
			"sport":       sport,
			"leg_count":   legCount,
			"quoted":      quoted,
			"skip_reason": skipReason,
			"quote_id":    qid,
			"yes":         yes,
			"no":          no,
			"latency":     latency,
			"received_at": receivedAt.Format(time.RFC3339),
		})
	}
	return logs
}

func (s *Server) fetchAcceptEventsData(ctx context.Context) []map[string]any {
	rows, err := s.db.Query(ctx, `
		SELECT
			quote_id, quote_req_id, sport, accepted_side, contracts_fp,
			is_hvm, status, fail_reason, accepted_at, confirmed_at
		FROM quote_accept_log
		ORDER BY accepted_at DESC
		LIMIT 50
	`)
	if err != nil {
		return nil
	}
	defer rows.Close()

	events := make([]map[string]any, 0)
	for rows.Next() {
		var qid, qrid, sport, side, status string
		var contracts *float64
		var isHVM bool
		var failReason *string
		var acceptedAt time.Time
		var confirmedAt *time.Time

		if err := rows.Scan(&qid, &qrid, &sport, &side, &contracts, &isHVM, &status, &failReason, &acceptedAt, &confirmedAt); err != nil {
			continue
		}

		var contractsVal *float64
		if contracts != nil {
			contractsVal = contracts
		}

		events = append(events, map[string]any{
			"quote_id":      qid,
			"quote_req_id":  qrid,
			"sport":         sport,
			"accepted_side": side,
			"contracts_fp":  contractsVal,
			"is_hvm":        isHVM,
			"status":        status,
			"fail_reason":   failReason,
			"accepted_at":   acceptedAt,
			"confirmed_at":  confirmedAt,
		})
	}
	return events
}

// HandleConfig GET/POST for managing bot parameters in Postgres and Redis
func (s *Server) HandleConfig(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()

	if r.Method == http.MethodGet {
		config := make(map[string]string)

		// Fetch configurations from Postgres bot_config table
		rows, err := s.db.Query(ctx, "SELECT key, value FROM bot_config")
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var k, v string
				if err := rows.Scan(&k, &v); err == nil {
					config[k] = v
				}
			}
		}

		// Ensure we always return a response
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(config)
		return
	}

	if r.Method == http.MethodPost {
		var body struct {
			Key   string `json:"key"`
			Value string `json:"value"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, "Invalid body", http.StatusBadRequest)
			return
		}

		if body.Key == "" {
			http.Error(w, "Missing key", http.StatusBadRequest)
			return
		}

		allowedKeys := map[string]bool{
			"config:vig:leg:1":   true,
			"config:vig:leg:2":   true,
			"config:vig:leg:3":   true,
			"config:vig:leg:4":   true,
			"config:limit:daily": true,
			"config:limit:sport": true,
			"config:limit:leg":   true,
			"circuit:global":     true,
		}

		allowed := allowedKeys[body.Key] || strings.HasPrefix(body.Key, "config:limit:sport:")
		if !allowed {
			http.Error(w, "Forbidden: Invalid configuration key", http.StatusForbidden)
			return
		}

		// Upsert configuration into Postgres bot_config
		query := `
			INSERT INTO bot_config (key, value, updated_at)
			VALUES ($1, $2, NOW())
			ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = NOW()
		`
		_, err := s.db.Exec(ctx, query, body.Key, body.Value)
		if err != nil {
			http.Error(w, "Database update failed", http.StatusInternalServerError)
			return
		}

		// Mirror the value to Redis for hot-path lookups and self-healing
		if s.rdb != nil {
			if err := s.rdb.Set(ctx, body.Key, body.Value, 0).Err(); err != nil {
				slog.Error("failed to mirror configuration key to Redis", "key", body.Key, "err", err)
			}
		}

		// Log specific admin actions for circuit:global to the Go terminal for visibility
		if body.Key == "circuit:global" {
			if body.Value == "HALT" {
				slog.Error("!!! ADMIN ACTION: Operations HALTED via Dashboard !!!")
			} else {
				s.safety.Reset()
				slog.Info("!!! ADMIN ACTION: Operations RESUMED via Dashboard !!!")
				s.safety.Reset()
			}
		}

		w.WriteHeader(http.StatusOK)
		json.NewEncoder(w).Encode(map[string]bool{"success": true})
		return
	}

	http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
}

// HandleAudit GET for fetching recent fills from Postgres
func (s *Server) HandleAudit(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	rows, err := s.db.Query(ctx, `
		SELECT 
			quote_id, quote_req_id, sport, contracts_fp, 
			accepted_side, cost_cents, max_payout_cents, COALESCE(confirmed_at, filled_at), legs
		FROM fill_log 
		ORDER BY COALESCE(confirmed_at, filled_at) DESC 
		LIMIT 50
	`)
	if err != nil {
		http.Error(w, "Database query failed", http.StatusInternalServerError)
		return
	}
	defer rows.Close()

	logs := make([]map[string]any, 0)
	for rows.Next() {
		var qid, qrid, sport, side string
		var contracts float64
		var cost, payout int64
		var confirmedAt *time.Time
		var legsRaw []byte

		if err := rows.Scan(&qid, &qrid, &sport, &contracts, &side, &cost, &payout, &confirmedAt, &legsRaw); err != nil {
			continue
		}

		var legs interface{}
		json.Unmarshal(legsRaw, &legs)

		logs = append(logs, map[string]any{
			"quote_id":         qid,
			"quote_req_id":     qrid,
			"sport":            sport,
			"contracts_fp":     contracts,
			"accepted_side":    side,
			"cost_cents":       cost,
			"max_payout_cents": payout,
			"confirmed_at":     confirmedAt,
			"legs":             legs,
		})
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(logs)
}

// HandleAcceptEvents GET for user accepts and confirm outcomes
func (s *Server) HandleAcceptEvents(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	events := s.fetchAcceptEventsData(ctx)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(events)
}

func (s *Server) fetchAnalyticsData(ctx context.Context) map[string]any {
	// 1. Fetch Daily P&L for the growth chart
	rows, err := s.db.Query(ctx, `
		SELECT filled_at::date as date, COALESCE(SUM(pnl_cents), 0) as pnl, COALESCE(SUM(cost_cents), 0) as volume
		FROM fill_log
		WHERE settled = true
		GROUP BY filled_at::date
		ORDER BY date ASC
		LIMIT 30
	`)

	dailyHistory := make([]map[string]any, 0)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var date time.Time
			var pnl, volume int64
			if err := rows.Scan(&date, &pnl, &volume); err == nil {
				dailyHistory = append(dailyHistory, map[string]any{
					"date":   date.Format("2006-01-02"),
					"pnl":    pnl,
					"volume": volume,
				})
			}
		}
	}

	// 2. Fetch Sport Distribution
	sportRows, err := s.db.Query(ctx, `
		SELECT sport, COALESCE(SUM(pnl_cents), 0) as pnl, COUNT(*) as trade_count
		FROM fill_log
		WHERE settled = true
		GROUP BY sport
	`)

	sports := make([]map[string]any, 0)
	if err == nil {
		defer sportRows.Close()
		for sportRows.Next() {
			var name string
			var pnl int64
			var count int
			if err := sportRows.Scan(&name, &pnl, &count); err == nil {
				sports = append(sports, map[string]any{
					"sport": name,
					"pnl":   pnl,
					"count": count,
				})
			}
		}
	}

	// 3. Performance Summary
	var winRate float64
	var totalTrades int
	_ = s.db.QueryRow(ctx, `
		SELECT 
			COUNT(*) as total,
			COALESCE(COUNT(*) FILTER (WHERE pnl_cents > 0) * 100.0 / NULLIF(COUNT(*), 0), 0) as win_rate
		FROM fill_log 
		WHERE settled = true
	`).Scan(&totalTrades, &winRate)

	var unsettledFillsCount int
	var settledFillsCount int
	_ = s.db.QueryRow(ctx, `
		SELECT 
			COUNT(*) FILTER (WHERE settled = false),
			COUNT(*) FILTER (WHERE settled = true)
		FROM fill_log
	`).Scan(&unsettledFillsCount, &settledFillsCount)

	var quotedRfqsCount int
	_ = s.db.QueryRow(ctx, `SELECT COUNT(*) FROM rfq_log WHERE quoted = true`).Scan(&quotedRfqsCount)

	s.mu.RLock()
	externalBal := s.lastBalance
	s.mu.RUnlock()

	return map[string]any{
		"daily_history":          dailyHistory,
		"sports":                 sports,
		"summary": map[string]any{
			"win_rate":              winRate,
			"total_trades":          totalTrades,
			"unsettled_fills_count": unsettledFillsCount,
			"settled_fills_count":   settledFillsCount,
			"quoted_rfqs_count":     quotedRfqsCount,
		},
		"external_balance_cents": externalBal,
	}
}

// HandleAnalytics GET for fetching historical P&L and performance metrics
func (s *Server) HandleAnalytics(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	data := s.fetchAnalyticsData(ctx)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(data)
}

// HandleDecisionLogs GET returns the last 50 RFQ decisions (quoted or skipped)
func (s *Server) HandleDecisionLogs(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	logs := s.fetchDecisionLogsData(ctx)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(logs)
}

// HandleLogin verifies administrative user credentials against the local database
func (s *Server) HandleLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	var req struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	normalizedEmail := strings.ToLower(strings.TrimSpace(req.Email))

	if normalizedEmail == "" || req.Password == "" {
		http.Error(w, "Email and password are required", http.StatusBadRequest)
		return
	}

	var id int
	var email string
	var passwordHash string
	var role string
	var isActive bool

	err := s.db.QueryRow(ctx, "SELECT id, email, password_hash, role, is_active FROM admin_users WHERE email = $1", normalizedEmail).Scan(&id, &email, &passwordHash, &role, &isActive)
	if err != nil {
		http.Error(w, "Invalid credentials", http.StatusUnauthorized)
		return
	}

	if req.Password != passwordHash || !isActive {
		http.Error(w, "Invalid credentials", http.StatusUnauthorized)
		return
	}

	// Update last login (best effort)
	_, _ = s.db.Exec(ctx, "UPDATE admin_users SET last_login = NOW() WHERE id = $1", id)

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{
		"id":    id,
		"email": email,
		"role":  role,
	})
}

// HandleDeposit POST endpoint for validating and registering a manual account deposit
func (s *Server) HandleDeposit(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var body struct {
		AmountCents int64 `json:"amount_cents"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	if body.AmountCents <= 0 {
		http.Error(w, "Amount must be positive", http.StatusBadRequest)
		return
	}

	// 1. Fetch live balance from Kalshi API
	liveBalance, err := s.eng.GetBalance(ctx)
	if err != nil {
		http.Error(w, "Failed to fetch live balance from Kalshi: "+err.Error(), http.StatusInternalServerError)
		return
	}

	// 2. Fetch active margin
	activeMargin, err := s.dbLogger.GetActiveMargin(ctx)
	if err != nil {
		http.Error(w, "Failed to fetch active margin: "+err.Error(), http.StatusInternalServerError)
		return
	}

	// 3. Verify and record deposit
	success, diff, err := s.dbLogger.VerifyAndRecordTransfer(ctx, body.AmountCents, "deposit", liveBalance, activeMargin)
	if err != nil {
		http.Error(w, "Database transaction failed: "+err.Error(), http.StatusInternalServerError)
		return
	}

	if !success {
		// Halt the bot immediately!
		slog.Error("CRITICAL TRANSFER DISCREPANCY: Halting bot!", "diff_cents", diff)
		s.rdb.Set(ctx, "circuit:global", "HALT", 0)
		s.rdb.Set(ctx, "safety:last_halt_reason", fmt.Sprintf("transfer_discrepancy:%d_cents", diff), 24*time.Hour)

		response := map[string]any{
			"success":     false,
			"diff_cents":  diff,
			"message":     fmt.Sprintf("Discrepancy of $%.2f detected! The bot has been halted for safety.", float64(diff)/100.0),
			"halted":      true,
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(response)
		return
	}

	// Trigger SSE update
	s.TriggerUpdate()

	response := map[string]any{
		"success": true,
		"message": "Deposit registered and validated successfully.",
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(response)
}

// HandleWithdraw POST endpoint for validating and registering a manual account withdrawal
func (s *Server) HandleWithdraw(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var body struct {
		AmountCents int64 `json:"amount_cents"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	if body.AmountCents <= 0 {
		http.Error(w, "Amount must be positive", http.StatusBadRequest)
		return
	}

	// 1. Fetch live balance from Kalshi API
	liveBalance, err := s.eng.GetBalance(ctx)
	if err != nil {
		http.Error(w, "Failed to fetch live balance from Kalshi: "+err.Error(), http.StatusInternalServerError)
		return
	}

	// 2. Fetch active margin
	activeMargin, err := s.dbLogger.GetActiveMargin(ctx)
	if err != nil {
		http.Error(w, "Failed to fetch active margin: "+err.Error(), http.StatusInternalServerError)
		return
	}

	// 3. Verify and record withdrawal (negative amount)
	success, diff, err := s.dbLogger.VerifyAndRecordTransfer(ctx, -body.AmountCents, "withdrawal", liveBalance, activeMargin)
	if err != nil {
		http.Error(w, "Database transaction failed: "+err.Error(), http.StatusInternalServerError)
		return
	}

	if !success {
		// Halt the bot immediately!
		slog.Error("CRITICAL TRANSFER DISCREPANCY: Halting bot!", "diff_cents", diff)
		s.rdb.Set(ctx, "circuit:global", "HALT", 0)
		s.rdb.Set(ctx, "safety:last_halt_reason", fmt.Sprintf("transfer_discrepancy:%d_cents", diff), 24*time.Hour)

		response := map[string]any{
			"success":     false,
			"diff_cents":  diff,
			"message":     fmt.Sprintf("Discrepancy of $%.2f detected! The bot has been halted for safety.", float64(diff)/100.0),
			"halted":      true,
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(response)
		return
	}

	// Trigger SSE update
	s.TriggerUpdate()

	response := map[string]any{
		"success": true,
		"message": "Withdrawal registered and validated successfully.",
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(response)
}

// HandleTransfersHistory GET endpoint for returning the manual funding history log
func (s *Server) HandleTransfersHistory(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	rows, err := s.db.Query(ctx, `
		SELECT id, timestamp, amount_cents, transfer_type
		FROM fund_transfers
		ORDER BY timestamp DESC
		LIMIT 100
	`)
	if err != nil {
		http.Error(w, "Database query failed", http.StatusInternalServerError)
		return
	}
	defer rows.Close()

	transfers := make([]map[string]any, 0)
	for rows.Next() {
		var id int64
		var timestamp time.Time
		var amount int64
		var transferType string

		if err := rows.Scan(&id, &timestamp, &amount, &transferType); err != nil {
			continue
		}

		transfers = append(transfers, map[string]any{
			"id":            id,
			"timestamp":     timestamp.Format(time.RFC3339),
			"amount_cents":  amount,
			"transfer_type": transferType,
		})
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(transfers)
}

// HandlePnLRange GET endpoint for dynamic date-range calculations
func (s *Server) HandlePnLRange(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	startStr := r.URL.Query().Get("start_date")
	endStr := r.URL.Query().Get("end_date")

	var startVal, endVal time.Time
	var err error

	if startStr != "" {
		startVal, err = time.Parse(time.RFC3339, startStr)
		if err != nil {
			startVal, err = time.Parse("2006-01-02", startStr)
		}
		if err != nil {
			http.Error(w, "Invalid start_date format, use YYYY-MM-DD or RFC3339", http.StatusBadRequest)
			return
		}
	} else {
		// Default to oldest snapshot
		err = s.db.QueryRow(ctx, `SELECT MIN(timestamp) FROM balance_snapshots`).Scan(&startVal)
		if err != nil || startVal.IsZero() {
			startVal = time.Now().AddDate(0, 0, -30)
		}
	}

	if endStr != "" {
		endVal, err = time.Parse(time.RFC3339, endStr)
		if err != nil {
			endVal, err = time.Parse("2006-01-02", endStr)
		}
		if err != nil {
			http.Error(w, "Invalid end_date format, use YYYY-MM-DD or RFC3339", http.StatusBadRequest)
			return
		}
	} else {
		endVal = time.Now()
	}

	// 1. Fetch snapshot closest to start_date
	var startCash, startMargin int64
	var startSnapTime time.Time
	err = s.db.QueryRow(ctx, `
		SELECT exchange_balance_cents, active_margin_cents, timestamp
		FROM balance_snapshots
		ORDER BY ABS(EXTRACT(EPOCH FROM (timestamp - $1))) ASC
		LIMIT 1
	`, startVal).Scan(&startCash, &startMargin, &startSnapTime)
	if err != nil {
		startCash = 0
		startMargin = 0
		startSnapTime = startVal
	}

	// 2. Fetch snapshot closest to end_date
	var endCash, endMargin int64
	var endSnapTime time.Time
	err = s.db.QueryRow(ctx, `
		SELECT exchange_balance_cents, active_margin_cents, timestamp
		FROM balance_snapshots
		ORDER BY ABS(EXTRACT(EPOCH FROM (timestamp - $1))) ASC
		LIMIT 1
	`, endVal).Scan(&endCash, &endMargin, &endSnapTime)
	if err != nil {
		endCash, _ = s.eng.GetBalance(ctx)
		endMargin, _ = s.dbLogger.GetActiveMargin(ctx)
		endSnapTime = endVal
	}

	// 3. Fetch sum of transfers in this time range
	var transfersSum int64
	err = s.db.QueryRow(ctx, `
		SELECT COALESCE(SUM(amount_cents), 0)
		FROM fund_transfers
		WHERE timestamp BETWEEN $1 AND $2
	`, startSnapTime, endSnapTime).Scan(&transfersSum)
	if err != nil {
		transfersSum = 0
	}

	// Calculate range P&L
	endTotal := endCash + endMargin
	startTotal := startCash + startMargin
	pnlCents := endTotal - startTotal - transfersSum

	response := map[string]any{
		"start_snapshot": map[string]any{
			"timestamp":    startSnapTime.Format(time.RFC3339),
			"cash_cents":   startCash,
			"margin_cents": startMargin,
			"total_cents":  startTotal,
		},
		"end_snapshot": map[string]any{
			"timestamp":    endSnapTime.Format(time.RFC3339),
			"cash_cents":   endCash,
			"margin_cents": endMargin,
			"total_cents":  endTotal,
		},
		"transfers_sum_cents": transfersSum,
		"pnl_cents":           pnlCents,
		"pnl_dollars":         float64(pnlCents) / 100.0,
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(response)
}

