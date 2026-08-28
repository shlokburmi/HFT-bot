package db

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

type KalshiMarket struct {
	Ticker      string `json:"ticker"`
	Title       string `json:"title"`
	Subtitle    string `json:"subtitle"`
	YesSubTitle string `json:"yes_sub_title"`
	NoSubTitle  string `json:"no_sub_title"`
}

type GetMarketResponse struct {
	Market KalshiMarket `json:"market"`
}

func fetchMarketDetails(ticker string) (*KalshiMarket, error) {
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Get("https://external-api.kalshi.com/trade-api/v2/markets/" + ticker)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("ticker not found: 404")
	}
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("unexpected status code %d: %s", resp.StatusCode, string(body))
	}

	var out GetMarketResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	return &out.Market, nil
}

type Logger struct {
	pool      *pgxpool.Pool
	mu        sync.RWMutex
	listeners []func()
}

func NewLogger(pool *pgxpool.Pool) *Logger {
	return &Logger{pool: pool}
}

func (l *Logger) OnUpdate(cb func()) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.listeners = append(l.listeners, cb)
}

func (l *Logger) trigger() {
	l.mu.RLock()
	defer l.mu.RUnlock()
	for _, cb := range l.listeners {
		go cb()
	}
}

// NotifyUpdate triggers all registered update listeners in-memory (e.g. to notify SSE clients without writing to the database).
func (l *Logger) NotifyUpdate() {
	l.trigger()
}

// RFQLog represents a record in rfq_log table
type RFQLog struct {
	QuoteReqID    string
	Sport         string
	LegCount      int
	Legs          interface{}
	ContractsFP   float64
	TargetCostUSD float64
	RequesterID   string
	Quoted        bool
	SkipReason    string
}

func (l *Logger) LogRFQ(ctx context.Context, rfq RFQLog) error {
	legsJSON, err := json.Marshal(rfq.Legs)
	if err != nil {
		return fmt.Errorf("marshal legs: %w", err)
	}

	query := `
		INSERT INTO rfq_log (quote_req_id, sport, leg_count, legs, contracts_fp, target_cost_usd, requester_id, quoted, skip_reason)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		ON CONFLICT (quote_req_id) DO NOTHING
	`
	_, err = l.pool.Exec(ctx, query,
		rfq.QuoteReqID,
		rfq.Sport,
		rfq.LegCount,
		legsJSON,
		rfq.ContractsFP,
		rfq.TargetCostUSD,
		rfq.RequesterID,
		rfq.Quoted,
		rfq.SkipReason,
	)
	if err == nil {
		l.trigger()
	}
	return err
}

// QuoteLog represents a record in quote_log table
type QuoteLog struct {
	QuoteID       string
	QuoteReqID    string
	YesPriceCents int
	NoPriceCents  int
	CompositeProb float64
	VigApplied    int
	LatencyMS     float64
}

func (l *Logger) LogQuote(ctx context.Context, q QuoteLog) error {
	query := `
		INSERT INTO quote_log (quote_id, quote_req_id, yes_price_cents, no_price_cents, composite_prob, vig_applied, latency_ms)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
	`
	_, err := l.pool.Exec(ctx, query,
		q.QuoteID,
		q.QuoteReqID,
		q.YesPriceCents,
		q.NoPriceCents,
		q.CompositeProb,
		q.VigApplied,
		q.LatencyMS,
	)
	if err == nil {
		l.trigger()
	}
	return err
}

// AcceptLog tracks when a user accepts our quote and whether confirm succeeded.
type AcceptLog struct {
	QuoteID      string
	QuoteReqID   string
	Sport        string
	AcceptedSide string
	ContractsFP  float64
	IsHVM        bool
}

func (l *Logger) LogQuoteAccept(ctx context.Context, a AcceptLog) error {
	query := `
		INSERT INTO quote_accept_log (quote_id, quote_req_id, sport, accepted_side, contracts_fp, is_hvm, status)
		VALUES ($1, $2, $3, $4, $5, $6, 'accepted')
		ON CONFLICT (quote_id) DO UPDATE SET
			accepted_side = EXCLUDED.accepted_side,
			contracts_fp = EXCLUDED.contracts_fp,
			is_hvm = EXCLUDED.is_hvm,
			status = 'accepted',
			fail_reason = NULL,
			updated_at = NOW()
	`
	_, err := l.pool.Exec(ctx, query,
		a.QuoteID,
		a.QuoteReqID,
		a.Sport,
		a.AcceptedSide,
		a.ContractsFP,
		a.IsHVM,
	)
	if err == nil {
		l.trigger()
	}
	return err
}

func (l *Logger) UpdateQuoteAcceptOutcome(ctx context.Context, quoteID, status, failReason string) error {
	query := `
		UPDATE quote_accept_log
		SET status = $1,
		    fail_reason = $2,
		    confirmed_at = CASE WHEN $1 = 'confirmed' THEN NOW() ELSE confirmed_at END,
		    updated_at = NOW()
		WHERE quote_id = $3
	`
	var reason *string
	if failReason != "" {
		reason = &failReason
	}
	_, err := l.pool.Exec(ctx, query, status, reason, quoteID)
	if err == nil {
		l.trigger()
	}
	return err
}

func (l *Logger) UpdateQuoteStatus(ctx context.Context, quoteID, status string, acceptedSide string) error {
	query := `
		UPDATE quote_log 
		SET status = $1, accepted_side = $2, status_updated_at = NOW()
		WHERE quote_id = $3
	`
	_, err := l.pool.Exec(ctx, query, status, acceptedSide, quoteID)
	if err == nil {
		l.trigger()
	}
	return err
}

// FillLog represents a record in fill_log table
type FillLog struct {
	QuoteID         string
	QuoteReqID      string
	Sport           string
	ContractsFP     float64
	AcceptedSide    string
	CostCents       int
	MaxPayoutCents  int
	YesPriceCents   int
	NoPriceCents    int
	Legs            interface{}
	ConfirmedAt     time.Time
	MarketTicker    string
}

func (l *Logger) LogFill(ctx context.Context, f FillLog) error {
	legsJSON, err := json.Marshal(f.Legs)
	if err != nil {
		return fmt.Errorf("marshal legs: %w", err)
	}

	query := `
		INSERT INTO fill_log (quote_id, quote_req_id, sport, contracts_fp, accepted_side, cost_cents, max_payout_cents, yes_price_cents, no_price_cents, legs, confirmed_at, market_ticker)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
	`
	_, err = l.pool.Exec(ctx, query,
		f.QuoteID,
		f.QuoteReqID,
		f.Sport,
		f.ContractsFP,
		f.AcceptedSide,
		f.CostCents,
		f.MaxPayoutCents,
		f.YesPriceCents,
		f.NoPriceCents,
		legsJSON,
		f.ConfirmedAt,
		f.MarketTicker,
	)
	if err == nil {
		l.trigger()
		// Start enrichment in the background immediately
		go func(quoteID string, legs interface{}, fallbackTicker string, fallbackSide string) {
			enrichCtx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			if err := l.EnrichFill(enrichCtx, quoteID, legs, fallbackTicker, fallbackSide); err != nil {
				slog.Error("LogFill async enrichment failed", "quote_id", quoteID, "err", err)
			}
		}(f.QuoteID, f.Legs, f.MarketTicker, f.AcceptedSide)
	}
	return err
}

func (l *Logger) EnrichFill(ctx context.Context, quoteID string, legs interface{}, fallbackTicker string, fallbackSide string) error {
	var b []byte
	var err error
	switch v := legs.(type) {
	case []byte:
		b = v
	case string:
		b = []byte(v)
	default:
		b, err = json.Marshal(legs)
		if err != nil {
			return fmt.Errorf("marshal legs failed: %w", err)
		}
	}

	var legMaps []map[string]interface{}
	if err := json.Unmarshal(b, &legMaps); err != nil {
		return fmt.Errorf("unmarshal legs failed: %w", err)
	}

	if len(legMaps) == 0 && fallbackTicker != "" {
		legMaps = append(legMaps, map[string]interface{}{
			"market_ticker": fallbackTicker,
			"side":          fallbackSide,
			"implied_prob":  "N/A",
			"fair_prob":     "N/A",
			"quoted_prob":   "N/A",
		})
	}

	if len(legMaps) == 0 {
		return nil
	}

	enrichedAny := false
	for i, leg := range legMaps {
		ticker, _ := leg["market_ticker"].(string)
		if ticker == "" {
			continue
		}

		_, hasTitle := leg["title"]
		_, hasSub := leg["subtitle"]
		_, hasYesSub := leg["yes_sub_title"]
		_, hasNoSub := leg["no_sub_title"]
		if hasTitle && hasSub && hasYesSub && hasNoSub {
			continue
		}

		if i > 0 {
			time.Sleep(1 * time.Second)
		}

		m, err := fetchMarketDetails(ticker)
		if err != nil {
			slog.Warn("failed to fetch market details for ticker", "ticker", ticker, "err", err)
			leg["title"] = "Unknown Bet"
			leg["subtitle"] = "Unknown Matchup"
			leg["yes_sub_title"] = "Yes"
			leg["no_sub_title"] = "No"
			enrichedAny = true
			continue
		}

		leg["title"] = m.Title
		leg["subtitle"] = m.Subtitle
		leg["yes_sub_title"] = m.YesSubTitle
		leg["no_sub_title"] = m.NoSubTitle
		enrichedAny = true
	}

	if !enrichedAny {
		return nil
	}

	enrichedLegsJSON, err := json.Marshal(legMaps)
	if err != nil {
		return fmt.Errorf("marshal enriched legs failed: %w", err)
	}

	query := `UPDATE fill_log SET legs = $1 WHERE quote_id = $2`
	_, err = l.pool.Exec(ctx, query, enrichedLegsJSON, quoteID)
	if err != nil {
		return fmt.Errorf("failed to update fill_log enriched legs: %w", err)
	}

	l.trigger()
	return nil
}

func (l *Logger) ReconcileMissingLegs(ctx context.Context) error {
	query := `
		SELECT quote_id, legs, COALESCE(market_ticker, ''), COALESCE(accepted_side, 'YES')
		FROM fill_log 
		WHERE legs IS NOT NULL 
		  AND (
		    jsonb_array_length(legs) = 0 OR
		    (
		      jsonb_array_length(legs) > 0 AND (
		        NOT (legs->0 ? 'title') OR
		        NOT (legs->0 ? 'subtitle') OR
		        NOT (legs->0 ? 'yes_sub_title') OR
		        NOT (legs->0 ? 'no_sub_title')
		      )
		    )
		  )
		LIMIT 100
	`
	rows, err := l.pool.Query(ctx, query)
	if err != nil {
		return fmt.Errorf("query missing legs failed: %w", err)
	}
	defer rows.Close()

	type row struct {
		quoteID        string
		legs           []byte
		marketTicker   string
		acceptedSide   string
	}
	var rowsToProcess []row

	for rows.Next() {
		var r row
		if err := rows.Scan(&r.quoteID, &r.legs, &r.marketTicker, &r.acceptedSide); err != nil {
			slog.Error("failed to scan missing legs row", "err", err)
			continue
		}
		rowsToProcess = append(rowsToProcess, r)
	}
	rows.Close()

	if len(rowsToProcess) == 0 {
		return nil
	}

	slog.Info("Starting reconciliation for missing market titles/subtitles", "count", len(rowsToProcess))

	for i, r := range rowsToProcess {
		if i > 0 {
			time.Sleep(1 * time.Second)
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		if err := l.EnrichFill(ctx, r.quoteID, r.legs, r.marketTicker, r.acceptedSide); err != nil {
			slog.Error("reconciliation failed for fill", "quote_id", r.quoteID, "err", err)
		}
	}

	slog.Info("Completed reconciliation for missing market titles/subtitles", "count", len(rowsToProcess))
	return nil
}

func (l *Logger) StartReconciliation(ctx context.Context) {
	go func() {
		time.Sleep(5 * time.Second)
		slog.Info("Running startup reconciliation for market titles/subtitles...")
		if err := l.ReconcileMissingLegs(ctx); err != nil {
			slog.Error("Startup reconciliation failed", "err", err)
		}
	}()

	go func() {
		for {
			now := time.Now()
			nextMidnight := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, now.Location())
			duration := time.Until(nextMidnight)

			slog.Info("Scheduling next midnight reconciliation", "next_midnight", nextMidnight.String(), "wait_duration", duration.String())

			select {
			case <-time.After(duration):
				slog.Info("Running scheduled midnight reconciliation...")
				if err := l.ReconcileMissingLegs(ctx); err != nil {
					slog.Error("Scheduled midnight reconciliation failed", "err", err)
				}
			case <-ctx.Done():
				return
			}
		}
	}()
}

func (l *Logger) GetUnsettledFillsByTicker(ctx context.Context, ticker string) ([]struct {
	Sport          string
	MaxPayoutCents int
}, error) {
	// Querying JSONB for the ticker. This handles both single markets and parlays.
	query := `
		SELECT sport, max_payout_cents 
		FROM fill_log 
		WHERE settled = FALSE AND (
			market_ticker = $1 OR legs @> $2 OR legs @> $3
		)
	`
	// Check if ticker is in a list of legs or is the main ticker if stored differently
	jsonPath1 := fmt.Sprintf(`[{"market_ticker": "%s"}]`, ticker)
	jsonPath2 := fmt.Sprintf(`[{"ticker": "%s"}]`, ticker)

	rows, err := l.pool.Query(ctx, query, ticker, jsonPath1, jsonPath2)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var results []struct {
		Sport          string
		MaxPayoutCents int
	}
	for rows.Next() {
		var res struct {
			Sport          string
			MaxPayoutCents int
		}
		if err := rows.Scan(&res.Sport, &res.MaxPayoutCents); err != nil {
			return nil, err
		}
		results = append(results, res)
	}
	return results, nil
}

func (l *Logger) MarkFillsAsSettled(ctx context.Context, ticker string) error {
	query := `
		UPDATE fill_log 
		SET settled = TRUE 
		WHERE settled = FALSE AND (
			market_ticker = $1 OR legs @> $2 OR legs @> $3
		)
	`
	jsonPath1 := fmt.Sprintf(`[{"market_ticker": "%s"}]`, ticker)
	jsonPath2 := fmt.Sprintf(`[{"ticker": "%s"}]`, ticker)
	
	_, err := l.pool.Exec(ctx, query, ticker, jsonPath1, jsonPath2)
	return err
}

func (l *Logger) GetInternalBalance(ctx context.Context) (int64, error) {
	query := `SELECT COALESCE(SUM(pnl_cents), 0) FROM fill_log WHERE settled = TRUE`
	var pnl int64
	err := l.pool.QueryRow(ctx, query).Scan(&pnl)
	return pnl, err
}

func (l *Logger) GetActiveMargin(ctx context.Context) (int64, error) {
	query := `
		SELECT COALESCE(SUM(
			CASE 
				WHEN LOWER(accepted_side) = 'no' THEN ROUND(yes_price_cents * contracts_fp)
				ELSE ROUND(no_price_cents * contracts_fp)
			END
		), 0)
		FROM fill_log
		WHERE settled = FALSE
	`
	var margin float64
	err := l.pool.QueryRow(ctx, query).Scan(&margin)
	return int64(math.Round(margin)), err
}


func (l *Logger) ApplySettlement(ctx context.Context, ticker, result string, revenue int) error {
	// 1. Find ALL unsettled fills containing this ticker
	queryFind := `
		SELECT id, max_payout_cents, cost_cents, accepted_side, yes_price_cents, no_price_cents, contracts_fp
		FROM fill_log 
		WHERE settled = FALSE AND (
			market_ticker = $1 OR legs @> $2 OR legs @> $3
		)
	`
	jsonPath1 := fmt.Sprintf(`[{"market_ticker": "%s"}]`, ticker)
	jsonPath2 := fmt.Sprintf(`[{"ticker": "%s"}]`, ticker)

	rows, err := l.pool.Query(ctx, queryFind, ticker, jsonPath1, jsonPath2)
	if err != nil {
		return err
	}
	defer rows.Close()

	type fill struct {
		id            string
		maxPayout     int
		cost          int
		acceptedSide  string
		yesPriceCents int
		noPriceCents  int
		contracts     float64
	}
	var fills []fill
	totalMaxPayout := 0

	for rows.Next() {
		var f fill
		if err := rows.Scan(&f.id, &f.maxPayout, &f.cost, &f.acceptedSide, &f.yesPriceCents, &f.noPriceCents, &f.contracts); err != nil {
			continue
		}
		fills = append(fills, f)
		totalMaxPayout += f.maxPayout
	}

	if len(fills) == 0 {
		return fmt.Errorf("no unsettled fills for ticker %s", ticker)
	}

	// 2. Distribute P&L across all fills using side-aware cost calculation
	for _, f := range fills {
		// Calculate the bot's cost based on the accepted side (YES side means bot took NO, and vice versa)
		var botCost int
		if strings.ToLower(f.acceptedSide) == "no" {
			botCost = int(math.Round(float64(f.yesPriceCents) * f.contracts))
		} else {
			botCost = int(math.Round(float64(f.noPriceCents) * f.contracts))
		}

		// Individual Revenue = Total Revenue * (f.maxPayout / totalMaxPayout)
		fRevenue := float64(revenue) * (float64(f.maxPayout) / float64(totalMaxPayout))
		fPnL := int(math.Round(fRevenue)) - botCost

		queryUpdate := `UPDATE fill_log SET settled = TRUE, market_result = $1, pnl_cents = $2 WHERE id = $3`
		if _, err := l.pool.Exec(ctx, queryUpdate, result, fPnL, f.id); err != nil {
			return fmt.Errorf("update fill %s failed: %w", f.id, err)
		}
	}

	l.trigger()
	return nil
}

func (l *Logger) RecordBalanceSnapshot(ctx context.Context, exchangeBalanceCents, activeMarginCents int64, eventType string) error {
	query := `
		INSERT INTO balance_snapshots (exchange_balance_cents, active_margin_cents, event_type)
		VALUES ($1, $2, $3)
	`
	_, err := l.pool.Exec(ctx, query, exchangeBalanceCents, activeMarginCents, eventType)
	return err
}

func (l *Logger) RecordFundTransfer(ctx context.Context, amountCents int64, transferType string) error {
	query := `
		INSERT INTO fund_transfers (amount_cents, transfer_type)
		VALUES ($1, $2)
	`
	_, err := l.pool.Exec(ctx, query, amountCents, transferType)
	return err
}

func (l *Logger) GetLastBalanceSnapshot(ctx context.Context) (int64, int64, time.Time, error) {
	query := `
		SELECT exchange_balance_cents, active_margin_cents, timestamp
		FROM balance_snapshots
		ORDER BY timestamp DESC
		LIMIT 1
	`
	var balance, margin int64
	var timestamp time.Time
	err := l.pool.QueryRow(ctx, query).Scan(&balance, &margin, &timestamp)
	return balance, margin, timestamp, err
}

func (l *Logger) VerifyAndRecordTransfer(ctx context.Context, amountCents int64, transferType string, liveBalanceCents int64, activeMarginCents int64) (bool, int64, error) {
	// 1. Get first snapshot (root baseline)
	var startBalance, startMargin int64
	err := l.pool.QueryRow(ctx, `
		SELECT exchange_balance_cents, active_margin_cents 
		FROM balance_snapshots 
		ORDER BY timestamp ASC 
		LIMIT 1
	`).Scan(&startBalance, &startMargin)
	
	// If no snapshot exists yet (first run/init), we cannot verify drift,
	// but we should allow recording the transfer as the initial starting point.
	if err != nil {
		// Create the transfer and snapshot inside a transaction
		tx, err := l.pool.Begin(ctx)
		if err != nil {
			return false, 0, err
		}
		defer tx.Rollback(ctx)

		_, err = tx.Exec(ctx, `
			INSERT INTO fund_transfers (amount_cents, transfer_type) 
			VALUES ($1, $2)
		`, amountCents, transferType)
		if err != nil {
			return false, 0, err
		}

		_, err = tx.Exec(ctx, `
			INSERT INTO balance_snapshots (exchange_balance_cents, active_margin_cents, event_type) 
			VALUES ($1, $2, $3)
		`, liveBalanceCents, activeMarginCents, transferType)
		if err != nil {
			return false, 0, err
		}

		err = tx.Commit(ctx)
		if err != nil {
			return false, 0, err
		}
		return true, 0, nil
	}

	// 2. Get all-time settled P&L
	pnl, err := l.GetInternalBalance(ctx)
	if err != nil {
		return false, 0, err
	}

	// 3. Get all-time transfers (prior to this new one)
	var totalTransfers int64
	err = l.pool.QueryRow(ctx, `SELECT COALESCE(SUM(amount_cents), 0) FROM fund_transfers`).Scan(&totalTransfers)
	if err != nil {
		return false, 0, err
	}

	// Expected Cash Balance BEFORE the new transfer
	expectedCashBefore := (startBalance + startMargin) + pnl + totalTransfers - activeMarginCents

	// For validation: Expected Cash AFTER the new transfer
	expectedCashAfter := expectedCashBefore + amountCents

	diff := liveBalanceCents - expectedCashAfter
	if diff < 0 {
		diff = -diff
	}

	// If discrepancy is > $1.00 (100 cents), we reject it
	if diff > 100 {
		return false, diff, nil
	}

	// 4. Write the transfer and the new snapshot in a transaction
	tx, err := l.pool.Begin(ctx)
	if err != nil {
		return false, 0, err
	}
	defer tx.Rollback(ctx)

	_, err = tx.Exec(ctx, `
		INSERT INTO fund_transfers (amount_cents, transfer_type) 
		VALUES ($1, $2)
	`, amountCents, transferType)
	if err != nil {
		return false, 0, err
	}

	_, err = tx.Exec(ctx, `
		INSERT INTO balance_snapshots (exchange_balance_cents, active_margin_cents, event_type) 
		VALUES ($1, $2, $3)
	`, liveBalanceCents, activeMarginCents, transferType)
	if err != nil {
		return false, 0, err
	}

	err = tx.Commit(ctx)
	if err != nil {
		return false, 0, err
	}

	return true, diff, nil
}


