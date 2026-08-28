package bot

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"rfqbot/internal/db"
	"rfqbot/internal/kalshi"
	"github.com/redis/go-redis/v9"
)

// ReconciliationEngine performs daily audits of exchange balances.
type ReconciliationEngine struct {
	log              *slog.Logger
	client           *kalshi.Client
	db               *db.Logger
	rdb              *redis.Client
	safety           *SafetyMonitor
	risk             *RiskEngine
	startingBankroll int64
}

func NewReconciliationEngine(log *slog.Logger, client *kalshi.Client, dbLog *db.Logger, rdb *redis.Client, safety *SafetyMonitor, risk *RiskEngine, startingBankroll int64) *ReconciliationEngine {
	return &ReconciliationEngine{
		log:              log,
		client:           client,
		db:               dbLog,
		rdb:              rdb,
		safety:           safety,
		risk:             risk,
		startingBankroll: startingBankroll,
	}
}

// Start launches the daily reconciliation loop.
func (r *ReconciliationEngine) Start(ctx context.Context) {
	// Run once on startup with auto-sync enabled
	r.Run(ctx, true)

	go func() {
		for {
			now := time.Now()
			// Next midnight
			next := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, now.Location())
			
			select {
			case <-time.After(time.Until(next)):
				r.Run(ctx, false) // Daily audit - do NOT auto-sync
			case <-ctx.Done():
				return
			}
		}
	}()
}

// Run performs the full audit: sync settlements -> compare balances.
// If isStartup is true, it verifies the baseline.
func (r *ReconciliationEngine) Run(ctx context.Context, isStartup bool) {
	r.log.Info("starting balance reconciliation audit")

	// 1. Sync settlements from Kalshi REST & Proactively Prune Redis Risk Exposure Keys
	// Look back 10 days to recover from multi-day shutdowns or halts
	minTS := time.Now().Add(-10 * 24 * time.Hour).UnixMilli()
	settlements, err := r.client.GetSettlements(ctx, minTS)
	if err != nil {
		r.log.Error("recon: failed to fetch settlements", "err", err)
	} else {
		for _, s := range settlements {
			if err := r.db.ApplySettlement(ctx, s.Ticker, s.Result, s.Revenue); err == nil {
				r.log.Info("recon: applied missed settlement", "ticker", s.Ticker, "result", s.Result)
			}

			// B. Self-Healing Risk Pruning: Call ClearLegExposure to release exposure
			// in case the WebSocket disconnected when the market resolved.
			if err := r.risk.ClearLegExposure(ctx, s.Ticker); err != nil {
				r.log.Error("recon: failed to clear leg exposure", "ticker", s.Ticker, "err", err)
			}
		}
		r.log.Info("recon: proactively pruned Redis risk keys for recent settlements")
	}

	// 2. Fetch current Kalshi balance
	externalBalance, err := r.client.GetBalance(ctx)
	if err != nil {
		r.log.Error("recon: failed to fetch Kalshi balance", "err", err)
		return
	}

	// 3. Sync initial balance logic
	pnl, err := r.db.GetInternalBalance(ctx)
	if err != nil {
		r.log.Error("recon: failed to calculate internal P&L", "err", err)
		return
	}

	activeMargin, err := r.db.GetActiveMargin(ctx)
	if err != nil {
		r.log.Error("recon: failed to calculate active margin", "err", err)
		return
	}

	// Set/Update Redis for telemetry/legacy compatibility
	if isStartup {
		r.rdb.Set(ctx, "bankroll:initial", r.startingBankroll, 0)
		r.log.Info("recon: startup baseline confirmed", "startingBankroll", r.startingBankroll)
	}

	// Capture and save balance snapshot asynchronously in a background goroutine
	go func() {
		eventType := "midnight"
		if isStartup {
			eventType = "startup"
		}
		if err := r.db.RecordBalanceSnapshot(context.Background(), externalBalance, activeMargin, eventType); err != nil {
			r.log.Error("recon: failed to record balance snapshot", "type", eventType, "err", err)
		} else {
			r.log.Info("recon: balance snapshot recorded", "type", eventType, "balance", externalBalance, "margin", activeMargin)
		}
	}()


	// Expected Cash Balance = Starting Bankroll + PnL - Active Margin
	internalBalance := r.startingBankroll + pnl - activeMargin

	// 5. Compare and Alert
	diff := externalBalance - internalBalance
	if diff < 0 {
		diff = -diff
	}

	r.log.Info("reconciliation audit complete", 
		"external", externalBalance, 
		"internal", internalBalance, 
		"diff_cents", diff,
		"pnl", pnl,
		"active_margin", activeMargin,
	)

	// Threshold: $1.00 (100 cents)
	if diff > 100 {
		r.log.Error("CRITICAL BALANCE DISCREPANCY DETECTED", 
			"diff", diff, 
			"external", externalBalance, 
			"internal", internalBalance,
		)
		// We don't necessarily halt for small drift, but we log it as error.
		// If diff is massive (>10% of bankroll), we should halt.
		if r.startingBankroll > 0 && diff > (r.startingBankroll / 10) {
			r.safety.TriggerHalt(ctx, fmt.Sprintf("massive_balance_discrepancy:%d", diff))
		}
	}
}
