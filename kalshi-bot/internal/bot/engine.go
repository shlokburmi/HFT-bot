package bot

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"math"
	"rfqbot/internal/config"
	"rfqbot/internal/db"
	"rfqbot/internal/kalshi"
	"rfqbot/internal/pricing"
	"rfqbot/internal/telegram"
	"rfqbot/internal/ticker"
	"sync"
	"sync/atomic"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
)

// Engine wires RFQ events to pricing and REST actions.
type Engine struct {
	cfg          *config.Config
	log          *slog.Logger
	client       *kalshi.Client
	price        pricing.Engine
	cache        *pricing.PriceCache
	pool         *pgxpool.Pool
	db           *db.Logger
	rdb          *redis.Client
	risk         *RiskEngine
	safety       *SafetyMonitor
	quotes       *quoteTracker
	activeRFQs   *activeRFQTracker
	dynamicSub   chan []string
	tg           *telegram.Client
	inFlightSubs sync.Map

	// Metrics
	rfqsReceived       atomic.Uint64
	singleLegsRejected atomic.Uint64 // counts RFQs rejected by single_leg_policy before any work
	activeHandlers     atomic.Int64
	startTime          time.Time

	// Rolling throughput window (tracks timestamps of the last N RFQs)
	throughputMu   sync.Mutex
	throughputRing []time.Time
}

func NewEngine(cfg *config.Config, log *slog.Logger, client *kalshi.Client, pe pricing.Engine, pc *pricing.PriceCache, pool *pgxpool.Pool, rdb *redis.Client, dbLog *db.Logger, risk *RiskEngine, safety *SafetyMonitor, dynamicSub chan []string, tg *telegram.Client) *Engine {
	return &Engine{
		cfg:            cfg,
		log:            log,
		client:         client,
		price:          pe,
		cache:          pc,
		pool:           pool,
		db:             dbLog,
		rdb:            rdb,
		risk:           risk,
		safety:         safety,
		quotes:         newQuoteTracker(rdb),
		activeRFQs:     newActiveRFQTracker(rdb),
		dynamicSub:     dynamicSub,
		tg:             tg,
		startTime:      time.Now(),
		throughputRing: make([]time.Time, 0, 10000),
	}
}

// StartBackgroundCleanup runs periodic pruning of in-memory maps to prevent memory leaks.
func (e *Engine) StartBackgroundCleanup(ctx context.Context) {
	cleanupTicker := time.NewTicker(5 * time.Minute)
	go func() {
		for {
			select {
			case <-cleanupTicker.C:
				e.log.Info("running background memory cleanup")
				// Remove quotes older than 2 hours
				e.quotes.Prune(2 * time.Hour)
				// Remove RFQs older than 2 minutes and release their pending holds
				for _, tr := range e.activeRFQs.PruneStale(2 * time.Minute) {
					var tickers []string
					for _, l := range tr.RFQ.MVESelectedLegs {
						tickers = append(tickers, l.MarketTicker)
					}
					sport := ticker.Parse(tr.RFQ.MarketTicker).Sport
					if err := e.risk.ReleaseReservation(ctx, tr.RFQ.ID, sport, tickers); err != nil {
						e.log.Warn("failed to release reservation on RFQ prune", "rfq_id", tr.RFQ.ID, "err", err)
					}
				}
				e.risk.ReconcileOrphanedPending(ctx)
				// Remove price data not updated for 12 hours
				e.cache.Prune(12 * time.Hour)
			case <-ctx.Done():
				cleanupTicker.Stop()
				return
			}
		}
	}()
}

// HandleWSMessage parses a single WebSocket JSON payload using typed structs.
func (e *Engine) HandleWSMessage(ctx context.Context, payload []byte) {
	e.activeHandlers.Add(1)
	defer e.activeHandlers.Add(-1)

	var env WSEvent
	if err := json.Unmarshal(payload, &env); err != nil {
		e.log.Debug("ws skip non-json", "err", err)
		return
	}
	typ := env.Type
	switch typ {
	case "rfq_created":
		e.onRFQCreated(ctx, env.Msg)
	case "quote_accepted":
		e.onQuoteAccepted(ctx, env.Msg)
	case "market_settled", "market_lifecycle":
		e.onMarketSettled(ctx, env.Msg)
	case "market_lifecycle_v2":
		e.onMarketLifecycleV2(ctx, env.Msg)
	case "orderbook_delta", "orderbook_snapshot":
		mkt, ok := e.cache.HandleDelta(payload)
		if ok {
			e.requoteAffectedRFQs(ctx, mkt)
		}
	case "quote_created", "quote_executed":
		e.log.Debug("ws event", "type", typ, "body", string(payload))
	case "rfq_deleted":
		var msg struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(env.Msg, &msg); err == nil && msg.ID != "" {
			// Check if this RFQ is currently being accepted/confirmed.
			// If it is, skip releasing the reservation because it is being committed by the quote confirmation flow.
			isAccepted, _ := e.rdb.Exists(ctx, fmt.Sprintf("rfq:accepted:%s", msg.ID)).Result()
			if isAccepted > 0 {
				e.log.Info("rfq_deleted: skipping reservation release because RFQ is being filled/accepted", "rfq_id", msg.ID)
				e.activeRFQs.remove(ctx, msg.ID)
				e.activeRFQs.releaseProcessing(ctx, msg.ID)
			} else {
				var tickers []string
				sport := ""
				if rfq, ok := e.activeRFQs.Get(msg.ID); ok {
					sport = ticker.Parse(rfq.MarketTicker).Sport
					for _, l := range rfq.MVESelectedLegs {
						tickers = append(tickers, l.MarketTicker)
					}
				}
				if err := e.risk.ReleaseReservation(ctx, msg.ID, sport, tickers); err != nil {
					e.log.Warn("failed to release reservation on rfq_deleted", "rfq_id", msg.ID, "err", err)
				}
				e.activeRFQs.remove(ctx, msg.ID)
				e.activeRFQs.releaseProcessing(ctx, msg.ID)
			}
		}
		e.log.Debug("ws event", "type", typ, "body", string(payload))
	case "error":
		e.log.Error("ws error", "type", typ, "body", string(payload))
	case "subscribed", "ok":
		// These messages can be massive (containing arrays of all subscribed tickers).
		// Log them at Debug level to prevent terminal/log bloat.
		e.log.Debug("ws control", "type", typ)
	default:
		if typ != "" {
			e.log.Debug("ws message", "type", typ)
		}
	}
}

// onRFQCreated is the hot path for incoming RFQ events.
//
// Design: two-phase parse + layered gate.
//
//	Phase 1 — Cheap gate (raw JSON, no heap alloc beyond the envelope):
//	  1a. Parse only the fields needed to decide: id, leg count, mve_collection_ticker.
//	  1b. Reject single-leg / non-parlay RFQs immediately — before Redis, pricing,
//	      safety monitor, or DB are touched. This is the dominant path in production
//	      because Kalshi sends single-market RFQs continuously.
//
//	Phase 2 — Full processing (only reaches here for 2+ leg parlays):
//	  2a. Full struct unmarshal.
//	  2b. Mandatory-field validation (id, contracts_fp, target_cost_dollars).
//	  2c. Redis concurrency circuit-breaker.
//	  2d. Pricing engine.
//	  2e. Safety latency recording.
//	  2f. Risk limit check.
//	  2g. REST quote submission.
//	  2h. Async DB logging.
func (e *Engine) onRFQCreated(ctx context.Context, rawMsg json.RawMessage) {
	// Guard: If globally halted, drop all incoming RFQs immediately to prevent any quoting
	if halt, _ := e.rdb.Get(ctx, "circuit:global").Result(); halt == "HALT" {
		return
	}

	// -------------------------------------------------------------------------
	// PHASE 1: Lightweight pre-filter — zero pricing/Redis/DB cost for singles.
	// -------------------------------------------------------------------------

	// We only need three fields to make the gate decision. Using a minimal
	// anonymous struct avoids allocating the full RFQMsg on the heap for the
	// overwhelming majority of calls that will be rejected here.
	var gate struct {
		ID                  string           `json:"id"`
		MVESelectedLegs     []pricing.MVELeg `json:"mve_selected_legs"`
		MVECollectionTicker string           `json:"mve_collection_ticker"`
	}
	if err := json.Unmarshal(rawMsg, &gate); err != nil {
		e.log.Warn("rfq_created: failed to parse gate fields — dropping", "err", err)
		return
	}

	// Gate 1: Must have a non-empty ID. Without it we cannot correlate anything.
	if gate.ID == "" {
		e.log.Warn("rfq_created: missing id — dropping")
		return
	}

	// Gate 2: Parlay-only policy.
	// A true MVE parlay always has ≥2 legs in mve_selected_legs AND a non-empty
	// mve_collection_ticker. We enforce both:
	//   • len < 2  → single-market bet or 1-leg MVE (not our product)
	//   • empty collection ticker → not a proper MVE parlay envelope
	legCount := len(gate.MVESelectedLegs)
	if legCount < 2 {
		e.singleLegsRejected.Add(1)
		e.log.Debug("rfq_created: rejected by single_leg_policy",
			"id", gate.ID,
			"legs", legCount,
			"total_rejected", e.singleLegsRejected.Load(),
		)
		e.db.NotifyUpdate()
		return
	}
	if gate.MVECollectionTicker == "" {
		e.singleLegsRejected.Add(1)
		e.log.Warn("rfq_created: rejected — parlay has legs but no mve_collection_ticker",
			"id", gate.ID,
			"legs", legCount,
		)
		e.db.NotifyUpdate()
		return
	}

	// -------------------------------------------------------------------------
	// PHASE 2: Full processing — only parlays reach here.
	// -------------------------------------------------------------------------

	// Dedup: only one goroutine may process a given RFQ ID at a time.
	if !e.activeRFQs.tryAcquireProcessing(ctx, gate.ID) {
		e.log.Debug("rfq_created: duplicate concurrent event — skipping", "id", gate.ID)
		return
	}
	defer e.activeRFQs.releaseProcessing(ctx, gate.ID)

	var msg RFQMsg
	if err := json.Unmarshal(rawMsg, &msg); err != nil {
		e.log.Warn("rfq_created: failed full parse for parlay — dropping", "id", gate.ID, "err", err)
		return
	}

	// Mandatory field validation before we spend any further resources.
	// ContractsFP and TargetCostDollars are required for risk math.
	if msg.ContractsFP == "" && msg.Contracts > 0 {
		msg.ContractsFP = fmt.Sprintf("%d.00", msg.Contracts)
	}

	if msg.ContractsFP == "" && msg.TargetCostDollars == "" {
		e.log.Debug("rfq_created: missing required numeric fields — dropping",
			"id", msg.ID,
			"contracts_fp", msg.ContractsFP,
			"contracts_int", msg.Contracts,
			"target_cost_dollars", msg.TargetCostDollars,
		)
		return
	}

	// Validate each leg has a non-empty market ticker. A leg without a ticker
	// cannot be priced and would silently corrupt our risk model.
	for i, leg := range msg.MVESelectedLegs {
		if leg.MarketTicker == "" {
			e.log.Debug("rfq_created: leg missing market_ticker — dropping",
				"id", msg.ID,
				"leg_index", i,
			)
			return
		}
		
		info := ticker.Parse(leg.MarketTicker)
		if !ticker.IsSportFocused(info.Sport) {
			e.log.Debug("rfq_created: dropped — leg is not sport-focused",
				"id", msg.ID,
				"ticker", leg.MarketTicker,
				"sport", info.Sport,
			)
			return
		}
	}

	// Build the canonical RFQ input used by the pricing engine and downstream.
	rfq := pricing.RFQInput{
		ID:                msg.ID,
		MarketTicker:      msg.MarketTicker,
		EventTicker:       msg.EventTicker,
		TargetCostDollars: msg.TargetCostDollars,
		ContractsFP:       msg.ContractsFP,
		MVECollection:     msg.MVECollectionTicker,
		MVESelectedLegs:   msg.MVESelectedLegs,
		IsHVM:             msg.IsHVM,
	}

	e.log.Debug("rfq: parlay accepted for processing",
		"id", rfq.ID,
		"collection", rfq.MVECollection,
		"legs", len(rfq.MVESelectedLegs),
		"hvm", rfq.IsHVM,
	)

	// Concurrency circuit-breaker — use active RFQ map size (no drift-prone counter).
	if e.activeRFQs.Count() >= e.cfg.MaxConcurrentRFQs {
		e.log.Warn("rfq: circuit-breaker — too many concurrent open RFQs, dropping",
			"id", rfq.ID,
			"open_count", e.activeRFQs.Count(),
			"limit", e.cfg.MaxConcurrentRFQs,
		)
		e.db.NotifyUpdate()
		return
	}
	e.rfqsReceived.Add(1)

	// Record timestamp for rolling throughput window
	now := time.Now()
	e.throughputMu.Lock()
	e.throughputRing = append(e.throughputRing, now)
	// Trim entries older than 60s to keep ring lean
	cutoff := now.Add(-60 * time.Second)
	start60 := 0
	for start60 < len(e.throughputRing) && e.throughputRing[start60].Before(cutoff) {
		start60++
	}
	e.throughputRing = e.throughputRing[start60:]
	e.throughputMu.Unlock()

	// ------------------------------------------------------------------
	// Pricing — only runs for valid parlays past all gates above.
	// ------------------------------------------------------------------
	start := time.Now()
	yes, no, enrichedLegs, pricingErr := e.price.Price(ctx, rfq)
	if enrichedLegs != nil {
		rfq.MVESelectedLegs = enrichedLegs
	}
	latency := time.Since(start).Seconds() * 1000
	e.safety.RecordLatency(ctx, latency)

	sport := ticker.Parse(rfq.MarketTicker).Sport

	// ------------------------------------------------------------------
	// Skip-reason resolution (in priority order).
	// ------------------------------------------------------------------
	skipReason := ""

	contracts := parseFloat(rfq.ContractsFP)
	noPrice := parseFloat(no)
	customerYesPrice := 1.0 - noPrice

	if contracts == 0 && rfq.TargetCostDollars != "" && customerYesPrice > 0 {
		targetCost := parseFloat(rfq.TargetCostDollars)
		contracts = targetCost / customerYesPrice
	}

	// Guard: Reject RFQs where contracts resolved to zero after all fallbacks.
	// A 0-contract quote is economically meaningless and wastes API calls.
	if contracts <= 0 && pricingErr == nil {
		e.log.Debug("rfq_created: zero contracts after parsing — dropping",
			"id", rfq.ID,
			"contracts_fp", rfq.ContractsFP,
			"target_cost", rfq.TargetCostDollars,
		)
		e.db.NotifyUpdate()
		return
	}

	switch {
	case pricingErr != nil:
		skipReason = pricingErr.Error()
		// Re-subscribe when orderbook data is missing or stale (>30s without WS update).
		e.queueOrderbookRefresh(msg.MVESelectedLegs)

	case !e.cfg.QuoteEnabled:
		skipReason = "quote_disabled"

	case e.cfg.DryRun:
		skipReason = "dry_run"
	}

	// Risk validation — atomic reserve before quoting (prevents over-exposure).
	var legTickers []string
	var payoutRiskCents int64
	if skipReason == "" {
		for _, l := range rfq.MVESelectedLegs {
			if l.MarketTicker != "" {
				legTickers = append(legTickers, l.MarketTicker)
			}
		}

		noPrice := parseFloat(no)
		noBidCents := int64(math.Round(noPrice * 100))
		payoutRiskCents = int64(math.Round(float64(noBidCents) * contracts))
		if payoutRiskCents < 0 {
			payoutRiskCents = 0
		}

		allowed, reason := e.risk.TryReserve(ctx, rfq.ID, sport, legTickers, payoutRiskCents)
		if !allowed {
			skipReason = reason
		}
	}

	quoted := skipReason == ""
	reserved := quoted

	if !quoted {
		e.log.Debug("rfq: parlay skipped",
			"id", rfq.ID,
			"reason", skipReason,
			"latency_ms", latency,
		)
		e.db.NotifyUpdate()
		return
	}

	e.log.Info("rfq: parlay priced — submitting NO-only quote",
		"id", rfq.ID,
		"yes", yes,
		"latency_ms", latency,
	)

	cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	qid, err := e.client.CreateQuote(cctx, kalshi.CreateQuoteRequest{
		RFQID:         rfq.ID,
		YesBid:        "0.00",
		NoBid:         no, // Submit the calculated NO bid to allow requesters to buy YES contracts
		RestRemainder: false,
	})
	if err != nil {
		e.log.Error("create quote failed", "rfq_id", rfq.ID, "err", err)
		if reserved {
			e.risk.ReleaseReservation(ctx, rfq.ID, sport, legTickers)
		}
		if IsBenignQuoteError(err) {
			e.activeRFQs.remove(ctx, rfq.ID)
		} else {
			e.safety.RecordError(ctx, err)
		}
		return
	}

	// Async log RFQ + quote (RFQ row must exist first — FK on quote_log).
	go func() {
		if logErr := e.db.LogRFQ(context.Background(), db.RFQLog{
			QuoteReqID:    rfq.ID,
			Sport:         sport,
			LegCount:      len(rfq.MVESelectedLegs),
			Legs:          rfq.MVESelectedLegs,
			ContractsFP:   contracts,
			TargetCostUSD: parseFloat(rfq.TargetCostDollars),
			RequesterID:   msg.CreatorID,
			Quoted:        true,
			SkipReason:    "",
		}); logErr != nil {
			e.log.Error("log rfq failed", "err", logErr)
			return
		}
		if logErr := e.db.LogQuote(context.Background(), db.QuoteLog{
			QuoteID:       qid,
			QuoteReqID:    rfq.ID,
			YesPriceCents: int(parseFloat(yes) * 100),
			NoPriceCents:  int(parseFloat(no) * 100),
			CompositeProb: 0,
			VigApplied:    0,
			LatencyMS:     latency,
		}); logErr != nil {
			e.log.Error("log quote failed", "err", logErr)
		}
	}()

	e.quotes.add(qid)
	e.activeRFQs.addOrUpdate(ctx, rfq, yes)
	e.log.Info("quoted", "rfq_id", rfq.ID, "quote_id", qid, "yes", yes, "no", no, "reserved_cents", payoutRiskCents)

	if e.tg != nil {
		e.tg.SendMessage(e.log, formatDetailedQuoteMessage(rfq, yes, no, latency))
	}
}

func (e *Engine) onQuoteAccepted(ctx context.Context, rawMsg json.RawMessage) {
	var msg QuoteAcceptedMsg
	if err := json.Unmarshal(rawMsg, &msg); err != nil {
		e.log.Warn("quote_accepted invalid msg format")
		return
	}
	qid := msg.QuoteID
	if qid == "" || !e.quotes.popOwnership(qid) {
		e.log.Debug("quote_accepted not ours", "quote_id", qid)
		return
	}

	// Mark the RFQ as accepted so that parallel rfq_deleted events do not release our reserved risk
	if err := e.rdb.Set(ctx, fmt.Sprintf("rfq:accepted:%s", msg.RFQID), "1", 30*time.Second).Err(); err != nil {
		e.log.Error("failed to set rfq:accepted lock in Redis", "rfq_id", msg.RFQID, "err", err)
	}

	rfq, ok := e.activeRFQs.Get(msg.RFQID)
	if !ok {
		e.log.Warn("quote accepted for untracked RFQ", "rfq_id", msg.RFQID)
	}

	var legTickers []string
	sport := "UNKNOWN"
	if ok {
		sport = ticker.Parse(rfq.MarketTicker).Sport
		for _, l := range rfq.MVESelectedLegs {
			legTickers = append(legTickers, l.MarketTicker)
		}
	} else if msg.MarketTicker != "" {
		legTickers = []string{msg.MarketTicker}
		sport = ticker.Parse(msg.MarketTicker).Sport
	}

	// NO-only safety guard: never confirm a YES-side fill
	if strings.ToLower(msg.AcceptedSide) == "yes" {
		e.log.Warn("NO-only guard: rejecting YES-side fill", "quote_id", qid, "rfq_id", msg.RFQID)
		e.risk.ReleaseReservation(ctx, msg.RFQID, sport, legTickers)
		e.activeRFQs.remove(ctx, msg.RFQID)
		go e.db.UpdateQuoteStatus(context.Background(), qid, "REJECTED", "no_only_guard")
		return
	}

	e.log.Info("quote accepted — confirming immediately", "quote_id", qid, "rfq_id", msg.RFQID)

	isHVM := msg.IsHVM || (ok && rfq.IsHVM)

	// Derive prices
	yesCents := int64(math.Round(float64(msg.YesBidDollars) * 100))
	noCents := int64(math.Round(float64(msg.NoBidDollars) * 100))
	if yesCents == 0 && noCents > 0 {
		yesCents = 100 - noCents
	} else if noCents == 0 && yesCents > 0 {
		noCents = 100 - yesCents
	}

	side := msg.AcceptedSide
	cost := yesCents
	if strings.ToLower(side) == "no" {
		cost = noCents
	}

	// Derive contracts
	contracts := float64(msg.ContractsAcceptedFP)
	if contracts == 0 {
		if strings.ToLower(side) == "no" {
			if msg.NoContractsFP > 0 {
				contracts = float64(msg.NoContractsFP)
			} else if msg.NoContractsOfferedFP > 0 {
				contracts = float64(msg.NoContractsOfferedFP)
			}
		} else if strings.ToLower(side) == "yes" {
			if msg.YesContractsFP > 0 {
				contracts = float64(msg.YesContractsFP)
			} else if msg.YesContractsOfferedFP > 0 {
				contracts = float64(msg.YesContractsOfferedFP)
			}
		}
	}

	// Fallback to target cost derivation if contracts is still 0
	if contracts == 0 && cost > 0 {
		targetCost := 0.0
		if msg.RFQTargetCostDollars > 0 {
			targetCost = float64(msg.RFQTargetCostDollars)
		} else if ok && rfq.TargetCostDollars != "" {
			targetCost = parseFloat(rfq.TargetCostDollars)
		}
		if targetCost > 0 {
			contracts = targetCost / (float64(cost) / 100.0)
			e.log.Info("contracts derived from target cost fallback", "derived_contracts", contracts, "target_cost", targetCost, "cost", cost)
		}
	}

	go e.db.LogQuoteAccept(context.Background(), db.AcceptLog{
		QuoteID:      qid,
		QuoteReqID:   msg.RFQID,
		Sport:        sport,
		AcceptedSide: msg.AcceptedSide,
		ContractsFP:  contracts,
		IsHVM:        isHVM,
	})

	timeout := 25 * time.Second
	if isHVM {
		timeout = 1 * time.Second
		e.log.Info("HVM detected — switching to 1s confirmation window", "quote_id", qid)
	}

	cctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	if err := e.client.ConfirmQuote(cctx, qid); err != nil {
		e.log.Error("confirm failed", "quote_id", qid, "rfq_id", msg.RFQID, "err", err)
		go e.db.UpdateQuoteAcceptOutcome(context.Background(), qid, "confirm_failed", err.Error())
		if !IsBenignQuoteError(err) {
			e.safety.RecordError(cctx, err)
		}
		e.risk.ReleaseReservation(cctx, msg.RFQID, sport, legTickers)
		e.activeRFQs.remove(ctx, msg.RFQID)
		go e.db.UpdateQuoteStatus(context.Background(), qid, "REJECTED", "")
		return
	}

	e.log.Info("confirmed", "quote_id", qid, "rfq_id", msg.RFQID)
	e.activeRFQs.remove(ctx, msg.RFQID)

	// Post-confirm bookkeeping runs async so we never delay the hot path again.
	go func() {
		rfqID := msg.RFQID
		e.db.UpdateQuoteAcceptOutcome(context.Background(), qid, "confirmed", "")
		e.db.UpdateQuoteStatus(context.Background(), qid, "ACCEPTED", side)

		var payoutRiskCents int64
		if strings.ToLower(side) == "yes" {
			payoutRiskCents = int64(math.Round(float64(noCents) * contracts))
		} else {
			payoutRiskCents = int64(math.Round(float64(yesCents) * contracts))
		}
		if payoutRiskCents < 0 {
			payoutRiskCents = 0
		}

		var legs interface{} = nil
		if ok {
			legs = rfq.MVESelectedLegs
		}

		e.risk.CommitReservation(context.Background(), rfqID, qid, sport, legTickers)

		totalCostCents := int(math.Round(float64(cost) * contracts))

		e.db.LogFill(context.Background(), db.FillLog{
			QuoteID:        qid,
			QuoteReqID:     rfqID,
			Sport:          sport,
			ContractsFP:    contracts,
			AcceptedSide:   side,
			CostCents:      totalCostCents,
			MaxPayoutCents: int(payoutRiskCents),
			YesPriceCents:  int(yesCents),
			NoPriceCents:   100 - int(yesCents),
			Legs:           legs,
			ConfirmedAt:    time.Now(),
			MarketTicker:   msg.MarketTicker,
		})

		if e.tg != nil {
			e.tg.SendQuotesMessage(e.log, formatDetailedFillMessage(rfq, msg, ok))
		}
	}()
}

// onMarketSettled clears exposure for markets that have ended.
func (e *Engine) onMarketSettled(ctx context.Context, rawMsg json.RawMessage) {
	var msg MarketSettledMsg
	if err := json.Unmarshal(rawMsg, &msg); err != nil {
		return
	}

	ticker := msg.MarketTicker
	status := msg.Status

	// If the market is settled, cleared, or determined, we free up the risk budget.
	if ticker != "" && (status == "settled" || status == "determined" || status == "cleared") {
		e.log.Info("market settled — full system cleanup", "ticker", ticker, "status", status)

		// 1. Release Risk (Leg + Sport + Total)
		e.risk.ClearLegExposure(ctx, ticker)

		// 2. Clear Price Cache
		e.cache.Delete(ticker)

		// 3. Remove Active RFQs containing this ticker
		e.activeRFQs.RemoveByTicker(ctx, ticker)
	}
}

// onMarketLifecycleV2 handles real-time market lifecycle events (v2).
// It performs two critical functions:
//  1. Discovery: For newly created/activated sports markets, it immediately queues them for subscription.
//  2. Settlement: For determined/settled markets, it triggers risk release and cache cleanup.
func (e *Engine) onMarketLifecycleV2(ctx context.Context, rawMsg json.RawMessage) {
	var msg struct {
		MarketTicker string `json:"market_ticker"`
		EventType    string `json:"event_type"`
	}
	if err := json.Unmarshal(rawMsg, &msg); err != nil {
		e.log.Warn("market_lifecycle_v2: failed to parse payload", "err", err)
		return
	}

	mktTicker := msg.MarketTicker
	eventType := msg.EventType

	if mktTicker == "" {
		return
	}

	e.log.Debug("market_lifecycle_v2 event received", "ticker", mktTicker, "event_type", eventType)

	switch eventType {
	case "created", "activated":
		info := ticker.Parse(mktTicker)
		if ticker.IsSportFocused(info.Sport) {
			select {
			case e.dynamicSub <- []string{mktTicker}:
				e.log.Debug("market_lifecycle_v2: dynamically subscribed to new market", "ticker", mktTicker)
			default:
				e.log.Warn("market_lifecycle_v2: dynamic subscription channel full", "ticker", mktTicker)
			}
		}
	case "settled", "determined", "cleared":
		// Full system risk cleanup (silent cache and memory cleanup, active exposure releases still log at INFO)
		e.log.Debug("market_lifecycle_v2: market closed — full risk cleanup", "ticker", mktTicker, "event_type", eventType)
		e.risk.ClearLegExposure(ctx, mktTicker)
		e.cache.Delete(mktTicker)
		e.activeRFQs.RemoveByTicker(ctx, mktTicker)
	}
}

// requoteAffectedRFQs recalculates and issues new quotes for active RFQs if the orderbook changes.
func (e *Engine) requoteAffectedRFQs(ctx context.Context, marketTicker string) {
	if halt, _ := e.rdb.Get(ctx, "circuit:global").Result(); halt == "HALT" {
		return
	}

	affected := e.activeRFQs.getAffectedRFQs(marketTicker)
	for _, tr := range affected {
		if !e.activeRFQs.TryLockForRequote(ctx, tr.RFQ.ID) {
			continue
		}

		yes, no, enrichedLegs, err := e.price.Price(ctx, tr.RFQ)
		if enrichedLegs != nil {
			tr.RFQ.MVESelectedLegs = enrichedLegs
		}
		if err != nil || yes == tr.LastYesBid {
			e.activeRFQs.ReleaseLock(ctx, tr.RFQ.ID)
			continue
		}

		var legTickers []string
		for _, l := range tr.RFQ.MVESelectedLegs {
			legTickers = append(legTickers, l.MarketTicker)
		}
		sport := ticker.Parse(tr.RFQ.MarketTicker).Sport
		contracts := parseFloat(tr.RFQ.ContractsFP)
		noPrice := parseFloat(no)
		customerYesPrice := 1.0 - noPrice
		if contracts == 0 && tr.RFQ.TargetCostDollars != "" && customerYesPrice > 0 {
			contracts = parseFloat(tr.RFQ.TargetCostDollars) / customerYesPrice
		}
		noBidCents := int64(math.Round(noPrice * 100))
		payoutRiskCents := int64(math.Round(float64(noBidCents) * contracts))
		if payoutRiskCents < 0 {
			payoutRiskCents = 0
		}

		allowed, _ := e.risk.TryReserve(ctx, tr.RFQ.ID, sport, legTickers, payoutRiskCents)
		if !allowed {
			e.activeRFQs.ReleaseLock(ctx, tr.RFQ.ID)
			continue
		}

		e.log.Info("requoting due to market delta", "rfq_id", tr.RFQ.ID, "old_yes", tr.LastYesBid, "new_yes", yes)

		cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
		qid, err := e.client.CreateQuote(cctx, kalshi.CreateQuoteRequest{
			RFQID:         tr.RFQ.ID,
			YesBid:        "0.00",
			NoBid:         no,
			RestRemainder: false,
		})
		cancel()

		if err == nil {
			e.quotes.add(qid)
			e.activeRFQs.addOrUpdate(ctx, tr.RFQ, yes)
			e.activeRFQs.markRequoted(ctx, tr.RFQ.ID)

			go func(id, reqId, y, n string) {
				e.db.LogQuote(context.Background(), db.QuoteLog{
					QuoteID:       id,
					QuoteReqID:    reqId,
					YesPriceCents: int(parseFloat(y) * 100),
					NoPriceCents:  int(parseFloat(n) * 100),
					LatencyMS:     0,
				})
			}(qid, tr.RFQ.ID, yes, no)
		} else {
			e.log.Error("requote failed", "rfq_id", tr.RFQ.ID, "err", err)
			e.risk.ReleaseReservation(ctx, tr.RFQ.ID, sport, legTickers)
			if IsBenignQuoteError(err) {
				e.activeRFQs.remove(ctx, tr.RFQ.ID)
			} else {
				e.activeRFQs.ReleaseLock(ctx, tr.RFQ.ID)
			}
		}
	}
}

func (e *Engine) GetBalance(ctx context.Context) (int64, error) {
	return e.client.GetBalance(ctx)
}

func str(v any) string {
	if v == nil {
		return ""
	}
	s, _ := v.(string)
	return s
}

func parseFloat(s string) float64 {
	if s == "" {
		return 0
	}
	var f float64
	fmt.Sscanf(s, "%f", &f)
	return f
}

const orderbookMaxAge = 30 * time.Second

// queueOrderbookRefresh re-subscribes to legs whose orderbook is missing or stale.
func (e *Engine) queueOrderbookRefresh(legs []pricing.MVELeg) {
	var refresh []string
	seen := make(map[string]bool)
	now := time.Now()
	for _, l := range legs {
		t := l.MarketTicker
		if t == "" || seen[t] {
			continue
		}

		// Debounce: check if we already requested a subscription for this ticker recently
		if lastReq, ok := e.inFlightSubs.Load(t); ok {
			if now.Sub(lastReq.(time.Time)) < 10*time.Second {
				continue
			}
		}

		priceData, ok := e.cache.Get(t)
		if !ok || time.Since(priceData.UpdatedAt) > orderbookMaxAge {
			refresh = append(refresh, t)
			seen[t] = true
			e.inFlightSubs.Store(t, now) // Mark as in-flight
			if ok {
				e.cache.Delete(t)
			}
		}
	}
	if len(refresh) == 0 {
		return
	}
	select {
	case e.dynamicSub <- refresh:
		e.log.Debug("rfq: queued orderbook refresh", "tickers", refresh)
	default:
		e.log.Warn("rfq: dynamic subscription channel full — ticker may be missed", "tickers", refresh)
	}
}

// GetStats returns internal metrics for the health API.
func (e *Engine) GetStats() map[string]int {
	// Calculate throughput: count RFQs received in the last 60 seconds (true rolling window)
	e.throughputMu.Lock()
	throughput := len(e.throughputRing)
	e.throughputMu.Unlock()

	return map[string]int{
		"active_rfqs":      e.activeRFQs.Count(),
		"tracked_quotes":   e.quotes.Count(),
		"price_cache":      e.cache.Count(),
		"throughput":       throughput,
		"uptime_seconds":   int(time.Since(e.startTime).Seconds()),
		"queue_pressure":   int(e.activeHandlers.Load()),
		"singles_rejected": int(e.singleLegsRejected.Load()), // how many single bets we blocked at the gate
	}
}

func cleanTickerName(marketTicker string, side string) string {
	info := ticker.Parse(marketTicker)
	if info.Entity != "" {
		entity := strings.ReplaceAll(info.Entity, "_", " ")
		suffix := strings.ToUpper(info.Suffix)
		if suffix == "ML" || info.IsMoneyline {
			return fmt.Sprintf("%s ML", entity)
		}
		if suffix != "" {
			return fmt.Sprintf("%s %s", entity, suffix)
		}
		return fmt.Sprintf("%s %s", entity, strings.ToUpper(side))
	}
	return marketTicker
}

func probToAmericanOdds(p float64) string {
	if p <= 0 || p >= 1 {
		return "N/A"
	}
	if p > 0.5 {
		odds := -100.0 * p / (1.0 - p)
		return fmt.Sprintf("%d", int(math.Round(odds)))
	} else {
		odds := 100.0 * (1.0 - p) / p
		return fmt.Sprintf("+%d", int(math.Round(odds)))
	}
}

func formatDetailedQuoteMessage(rfq pricing.RFQInput, yesPriceStr, noPriceStr string, latency float64) string {
	noPrice := parseFloat(noPriceStr)
	noCents := int(math.Round(noPrice * 100))
	customerYesPrice := 1.0 - noPrice

	contracts := parseFloat(rfq.ContractsFP)
	if contracts == 0 && rfq.TargetCostDollars != "" && customerYesPrice > 0 {
		targetCost := parseFloat(rfq.TargetCostDollars)
		contracts = math.Round(targetCost / customerYesPrice)
		if contracts < 1 {
			contracts = 1
		}
	} else {
		contracts = math.Round(contracts)
	}

	costUSD := noPrice * contracts
	maxWinUSD := customerYesPrice * contracts

	bookedOdds := probToAmericanOdds(noPrice)

	var quotedProb, fairProb, edgeStr string
	if len(rfq.MVESelectedLegs) > 0 {
		firstLeg := rfq.MVESelectedLegs[0]
		fairProb = firstLeg.OverallFair
		edgeStr = firstLeg.OverallEdge
		quotedProb = firstLeg.QuotedProb
	} else {
		quotedProb = fmt.Sprintf("%.2f%%", customerYesPrice*100.0)
		fairProb = "N/A"
		edgeStr = "N/A"
	}

	var legsText strings.Builder
	for i, leg := range rfq.MVESelectedLegs {
		oddsPart := ""
		if leg.Odds != "" {
			oddsPart = fmt.Sprintf(" (%s)", leg.Odds)
		}
		probPart := ""
		if leg.ImpliedProb != "" {
			probPart = fmt.Sprintf(" %s", leg.ImpliedProb)
		}

		legsText.WriteString(fmt.Sprintf("%d. %s (%s)%s%s\n",
			i+1,
			cleanTickerName(leg.MarketTicker, leg.Side),
			strings.ToUpper(leg.Side),
			oddsPart,
			probPart,
		))
	}

	return fmt.Sprintf(
		"🚀 <b>PARLAY QUOTED!</b>\n\n"+
			"📋 <b>RFQ Details</b>\n"+
			"• RFQ ID: <code>%s</code>\n"+
			"• Contracts: %.0f\n"+
			"• Max Risk: $%.2f\n"+
			"• Max Win: $%.2f\n\n"+
			"📝 <b>Legs (%d)</b>\n%s\n"+
			"🎲 <b>Pricing Details</b>\n"+
			"• Quoted Probability: %s\n"+
			"• Booked Price: %d¢ (%s)\n"+
			"• Fair Probability: %s\n"+
			"• Added Edge: %s\n"+
			"• Latency: %.0fms",
		rfq.ID,
		contracts,
		costUSD,
		maxWinUSD,
		len(rfq.MVESelectedLegs),
		legsText.String(),
		quotedProb,
		noCents, bookedOdds,
		fairProb,
		edgeStr,
		latency,
	)
}

func formatDetailedFillMessage(rfq pricing.RFQInput, msg QuoteAcceptedMsg, ok bool) string {
	side := strings.ToLower(msg.AcceptedSide)
	yesPrice := float64(msg.YesBidDollars)
	noPrice := float64(msg.NoBidDollars)

	yesCents := int(math.Round(yesPrice * 100))
	noCents := int(math.Round(noPrice * 100))

	if yesCents == 0 && noCents > 0 {
		yesCents = 100 - noCents
	} else if noCents == 0 && yesCents > 0 {
		noCents = 100 - yesCents
	}

	costCents := yesCents
	if side == "no" {
		costCents = noCents
	}

	contracts := float64(msg.ContractsAcceptedFP)
	if contracts == 0 {
		if side == "no" {
			if msg.NoContractsFP > 0 {
				contracts = float64(msg.NoContractsFP)
			} else if msg.NoContractsOfferedFP > 0 {
				contracts = float64(msg.NoContractsOfferedFP)
			}
		} else if side == "yes" {
			if msg.YesContractsFP > 0 {
				contracts = float64(msg.YesContractsFP)
			} else if msg.YesContractsOfferedFP > 0 {
				contracts = float64(msg.YesContractsOfferedFP)
			}
		}
	}

	if contracts == 0 && costCents > 0 {
		targetCost := 0.0
		if msg.RFQTargetCostDollars > 0 {
			targetCost = float64(msg.RFQTargetCostDollars)
		} else if ok && rfq.TargetCostDollars != "" {
			targetCost = parseFloat(rfq.TargetCostDollars)
		}
		if targetCost > 0 {
			contracts = targetCost / (float64(costCents) / 100.0)
		}
	}

	costUSD := (float64(costCents) / 100.0) * contracts
	maxWinUSD := (1.0 - (float64(costCents) / 100.0)) * contracts

	var bookedOdds string
	if side == "yes" {
		bookedOdds = probToAmericanOdds(float64(yesCents) / 100.0)
	} else {
		bookedOdds = probToAmericanOdds(float64(noCents) / 100.0)
	}

	var quotedProb, fairProb, edgeStr string
	var legsText strings.Builder

	if ok && len(rfq.MVESelectedLegs) > 0 {
		firstLeg := rfq.MVESelectedLegs[0]
		fairProb = firstLeg.OverallFair
		edgeStr = firstLeg.OverallEdge
		quotedProb = firstLeg.QuotedProb

		for i, leg := range rfq.MVESelectedLegs {
			oddsPart := ""
			if leg.Odds != "" {
				oddsPart = fmt.Sprintf(" (%s)", leg.Odds)
			}
			probPart := ""
			if leg.ImpliedProb != "" {
				probPart = fmt.Sprintf(" %s", leg.ImpliedProb)
			}

			legsText.WriteString(fmt.Sprintf("%d. %s (%s)%s%s\n",
				i+1,
				cleanTickerName(leg.MarketTicker, leg.Side),
				strings.ToUpper(leg.Side),
				oddsPart,
				probPart,
			))
		}
	} else {
		quotedProb = "N/A"
		fairProb = "N/A"
		edgeStr = "N/A"
		legsText.WriteString("Leg details unavailable (stale RFQ cache)\n")
	}

	return fmt.Sprintf(
		"🎉 <b>PARLAY FILLED!</b>\n"+
			"<i>Quote accepted - position opened</i>\n\n"+
			"📋 <b>RFQ Details</b>\n"+
			"• RFQ ID: <code>%s</code>\n"+
			"• Quote ID: <code>%s</code>\n"+
			"• Contracts: %.0f\n"+
			"• Position Side: %s\n"+
			"• Cost per Contract: %d¢ (YES: %d¢ | NO: %d¢)\n"+
			"• Max Risk: $%.2f\n"+
			"• Max Win: $%.2f\n\n"+
			"📝 <b>Legs (%d)</b>\n%s\n"+
			"🎲 <b>Pricing Details</b>\n"+
			"• Quoted Probability: %s\n"+
			"• Booked Odds: %s\n"+
			"• Fair Probability: %s\n"+
			"• Added Edge: %s",
		msg.RFQID,
		msg.QuoteID,
		contracts,
		strings.ToUpper(side),
		costCents, yesCents, 100-yesCents,
		costUSD,
		maxWinUSD,
		len(rfq.MVESelectedLegs),
		legsText.String(),
		quotedProb,
		bookedOdds,
		fairProb,
		edgeStr,
	)
}
