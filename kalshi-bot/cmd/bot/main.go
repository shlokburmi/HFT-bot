package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"rfqbot/internal/auth"
	"rfqbot/internal/bot"
	"rfqbot/internal/config"
	"rfqbot/internal/db"
	"rfqbot/internal/health"
	"rfqbot/internal/kalshi"
	"rfqbot/internal/pricing"
	"rfqbot/internal/redis"
	"rfqbot/internal/ws"
	"rfqbot/internal/safety"
	"rfqbot/internal/telegram"

	"github.com/joho/godotenv"
)

func main() {
	// Load .env file if it exists
	_ = godotenv.Load()

	// 0. MANDATORY SAFETY CHECK: NTP Clock Sync
	// Section 2.5 of 2.md: If drift > 500ms, abort startup.
	if err := safety.CheckClockDrift(); err != nil {
		fmt.Printf("Startup Aborted: %v\n", err)
		os.Exit(1)
	}

	log := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))

	cfg, err := config.FromEnv()
	if err != nil {
		log.Error("config", "err", err)
		os.Exit(1)
	}

	signer, err := auth.NewSigner(cfg.PrivateKeyPath, cfg.APIKeyID)
	if err != nil {
		log.Error("auth", "err", err)
		os.Exit(1)
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	// Connect to Infrastructure
	pool, err := db.Connect(ctx, cfg.DBURL)
	if err != nil {
		log.Error("postgres", "err", err)
		os.Exit(1)
	}
	defer pool.Close()

	rdb, err := redis.Connect(ctx, cfg.RedisURL)
	if err != nil {
		log.Error("redis", "err", err)
		os.Exit(1)
	}
	defer rdb.Close()

	kc := kalshi.NewClient(cfg.RESTBase, signer)
	pc := pricing.NewPriceCache()
	risk := bot.NewRiskEngine(cfg, log, rdb, pool)
	pe, err := pricing.NewEngine(cfg, pc, risk)
	if err != nil {
		log.Error("pricing", "err", err)
		os.Exit(1)
	}

	dbLog := db.NewLogger(pool)
	dbLog.StartReconciliation(ctx)
	safety := bot.NewSafetyMonitor(log, rdb)
	
	// Dynamic subscription channel for missing tickers
	dynamicSub := make(chan []string, 100)
	
	tg := telegram.NewClient(cfg.TelegramBotToken, cfg.TelegramChatID, cfg.TelegramQuotesChatID)
	eng := bot.NewEngine(cfg, log, kc, pe, pc, pool, rdb, dbLog, risk, safety, dynamicSub, tg)
	eng.StartBackgroundCleanup(ctx)

	clock := bot.NewClockMonitor(log, safety)
	clock.Start(ctx)

	recon := bot.NewReconciliationEngine(log, kc, dbLog, rdb, safety, risk, cfg.StartingBankrollCents)
	recon.Start(ctx)

	log.Info("rfqbot starting",
		"rest", cfg.RESTBase,
		"ws", cfg.WebSocketURL,
		"dry_run", cfg.DryRun,
		"quote_enabled", cfg.QuoteEnabled,
		"strategy", cfg.Strategy,
	)

	// Start Health Check API
	healthSrv := health.NewServer(rdb, pool, dbLog, eng, safety, os.Getenv("INTERNAL_SHARED_SECRET"), cfg.MaxConcurrentRFQs)
	healthSrv.Start(ctx)
	mux := http.NewServeMux()
	mux.HandleFunc("/health", healthSrv.WithCORS(healthSrv.WithAuth(healthSrv.HandleHealth)))
	mux.HandleFunc("/stream", healthSrv.WithCORS(healthSrv.WithAuth(healthSrv.HandleStream)))
	mux.HandleFunc("/analytics", healthSrv.WithCORS(healthSrv.WithAuth(healthSrv.HandleAnalytics)))
	mux.HandleFunc("/config", healthSrv.WithCORS(healthSrv.WithAuth(healthSrv.HandleConfig)))
	mux.HandleFunc("/audit", healthSrv.WithCORS(healthSrv.WithAuth(healthSrv.HandleAudit)))
	mux.HandleFunc("/accept-events", healthSrv.WithCORS(healthSrv.WithAuth(healthSrv.HandleAcceptEvents)))
	mux.HandleFunc("/logs", healthSrv.WithCORS(healthSrv.WithAuth(healthSrv.HandleDecisionLogs)))
	mux.HandleFunc("/login", healthSrv.WithCORS(healthSrv.WithAuth(healthSrv.HandleLogin)))
	mux.HandleFunc("/transfers/deposit", healthSrv.WithCORS(healthSrv.WithAuth(healthSrv.HandleDeposit)))
	mux.HandleFunc("/transfers/withdraw", healthSrv.WithCORS(healthSrv.WithAuth(healthSrv.HandleWithdraw)))
	mux.HandleFunc("/transfers/history", healthSrv.WithCORS(healthSrv.WithAuth(healthSrv.HandleTransfersHistory)))
	mux.HandleFunc("/analytics/pnl", healthSrv.WithCORS(healthSrv.WithAuth(healthSrv.HandlePnLRange)))
	healthHost := os.Getenv("HEALTH_HOST")
	if healthHost == "" {
		healthHost = "0.0.0.0"
	}
	healthPort := os.Getenv("HEALTH_PORT")
	if healthPort == "" {
		healthPort = "8080"
	}
	go func() {
		addr := healthHost + ":" + healthPort
		log.Info("Health API listening", "addr", addr)
		if err := http.ListenAndServe(addr, mux); err != nil {
			log.Error("health server failed", "err", err)
		}
	}()
	// 1. Fetch Active Markets (needed for orderbook subscription)
	tickers, err := kc.GetMarkets(ctx)
	if err != nil {
		log.Error("get markets", "err", err)
		// Don't exit here, maybe we can still process RFQs even if initial pricing is blind
	}
	log.Info("active markets fetched", "count", len(tickers))

	// 2. Market Lifecycle Loop (Settlement/Risk Unclogging)
	// We do not need specific tickers to listen to general lifecycle events
	go ws.RunDialLoop(ctx, log.With("channel", "market_lifecycle"), cfg.WebSocketURL, signer, eng.HandleWSMessage, []string{"market_lifecycle_v2"}, nil, 0, 0, nil)

	// 3. Orderbook Loop (Market Data)
	startupTickers := tickers
	var lastCancel context.CancelFunc
	orderbookParams := func() map[string]any {
		if lastCancel != nil {
			lastCancel()
		}
		connCtx, cancel := context.WithCancel(ctx)
		lastCancel = cancel

		var activeTickers []string
		if len(startupTickers) > 0 {
			activeTickers = startupTickers
			startupTickers = nil // Clear so that reconnects fetch fresh markets
		} else {
			var err error
			activeTickers, err = kc.GetMarkets(context.Background())
			if err != nil {
				log.Error("failed to get active markets on reconnect, falling back to cache", "err", err)
				activeTickers = pc.GetActiveTickers()
			}
		}

		unique := make(map[string]bool)
		var merged []string
		for _, t := range activeTickers {
			if !unique[t] {
				unique[t] = true
				merged = append(merged, t)
			}
		}
		for _, t := range pc.GetActiveTickers() {
			if !unique[t] {
				unique[t] = true
				merged = append(merged, t)
			}
		}

		// Batching subscription to avoid connection drops due to buffer overflow (Kalshi Error 25)
		var initialTickers []string
		if len(merged) > 100 {
			initialTickers = merged[:100]
			go func(remaining []string) {
				time.Sleep(3 * time.Second) // Wait for logon/first batch to stabilize
				batchSize := 100
				for i := 0; i < len(remaining); i += batchSize {
					end := i + batchSize
					if end > len(remaining) {
						end = len(remaining)
					}
					select {
					case dynamicSub <- remaining[i:end]:
						log.Debug("queued startup batch subscription", "count", end-i)
					case <-connCtx.Done(): // Terminate when this connection session is replaced/closed
						return
					}
					time.Sleep(1 * time.Second) // Staggered sleep to prevent slow consumer buffer overflows
				}
			}(merged[100:])
		} else {
			initialTickers = merged
		}

		return map[string]any{
			"market_tickers": initialTickers,
		}
	}
	// orderbook_delta does not support sharding, pass 0, 0
	go ws.RunDialLoop(ctx, log.With("channel", "orderbook"), cfg.WebSocketURL, signer, eng.HandleWSMessage, []string{"orderbook_delta"}, orderbookParams, 0, 0, dynamicSub)

	// 4. Cache Warm-Up
	// We wait 3 seconds to let the initial orderbook_snapshots arrive and populate our cache 
	// before we start listening to RFQs. This fixes the "Snapshot Latency" cache misses.
	log.Info("warming up price cache for 3 seconds...")
	time.Sleep(3 * time.Second)

	// 5. Communications Loop (RFQs)
	if cfg.InProcessSharding && cfg.ShardFactor > 1 {
		log.Info("starting in-process sharding", "shards", cfg.ShardFactor)
		for i := 0; i < cfg.ShardFactor; i++ {
			go ws.RunDialLoop(ctx, log.With("channel", "communications", "shard_key", i), cfg.WebSocketURL, signer, eng.HandleWSMessage, []string{"communications"}, nil, cfg.ShardFactor, i, nil)
		}
	} else {
		go ws.RunDialLoop(ctx, log.With("channel", "communications", "shard_key", cfg.ShardKey), cfg.WebSocketURL, signer, eng.HandleWSMessage, []string{"communications"}, nil, cfg.ShardFactor, cfg.ShardKey, nil)
	}

	<-ctx.Done()
	log.Info("shutdown")
}
