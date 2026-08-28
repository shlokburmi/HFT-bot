package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// Config holds runtime options loaded from the environment.
type Config struct {
	APIKeyID        string
	PrivateKeyPath  string
	RESTBase        string // e.g. https://demo-api.kalshi.co/trade-api/v2
	WebSocketURL    string // e.g. wss://demo-api.kalshi.co/trade-api/ws/v2
	DryRun          bool   // if true, never POST quotes (default true)
	QuoteEnabled    bool   // if false, skip pricing/quote path entirely
	Strategy        string // noop | fixed
	FixedYesBid     string // dollar string e.g. "0.48"
	FixedNoBid      string
	ShardFactor     int
	ShardKey        int
	InProcessSharding bool
	ConfirmParallel bool // confirm in separate goroutine (still immediate)

	// Infrastructure
	DBURL    string
	RedisURL string

	// Risk Limits
	MaxConcurrentRFQs     int

	// Telegram Reporting
	TelegramBotToken     string
	TelegramChatID       string
	TelegramQuotesChatID string

	StartingBankrollCents int64
}

func FromEnv() (*Config, error) {
	c := &Config{
		APIKeyID:       strings.TrimSpace(os.Getenv("KALSHI_ACCESS_KEY_ID")),
		PrivateKeyPath: strings.TrimSpace(os.Getenv("KALSHI_PRIVATE_KEY_PATH")),
		RESTBase:       strings.TrimSpace(os.Getenv("KALSHI_REST_BASE")),
		WebSocketURL:   strings.TrimSpace(os.Getenv("KALSHI_WS_URL")),
		Strategy:       strings.TrimSpace(os.Getenv("KALSHI_STRATEGY")),
		FixedYesBid:    strings.TrimSpace(os.Getenv("KALSHI_FIXED_YES_BID")),
		FixedNoBid:     strings.TrimSpace(os.Getenv("KALSHI_FIXED_NO_BID")),
		DBURL:          strings.TrimSpace(os.Getenv("DATABASE_URL")),
		RedisURL:       strings.TrimSpace(os.Getenv("REDIS_URL")),
		MaxConcurrentRFQs:     getenvInt("KALSHI_MAX_CONCURRENT_RFQS", 80),
		TelegramBotToken:      strings.TrimSpace(os.Getenv("TELEGRAM_BOT_TOKEN")),
		TelegramChatID:        strings.TrimSpace(os.Getenv("TG_QUOTE_ID")),
		TelegramQuotesChatID:  strings.TrimSpace(os.Getenv("TG_FILLED_QUOTE_ID")),
		StartingBankrollCents: getenvInt64("STARTING_BANKROLL_CENTS", 50000),
	}

	if c.APIKeyID == "" {
		return nil, fmt.Errorf("KALSHI_ACCESS_KEY_ID is required")
	}
	if c.PrivateKeyPath == "" {
		return nil, fmt.Errorf("KALSHI_PRIVATE_KEY_PATH is required")
	}

	if c.RESTBase == "" {
		c.RESTBase = "https://demo-api.kalshi.co/trade-api/v2"
	}
	if c.WebSocketURL == "" {
		c.WebSocketURL = "wss://demo-api.kalshi.co/trade-api/ws/v2"
	}

	c.DryRun = getenvBool("KALSHI_DRY_RUN", true)
	c.QuoteEnabled = getenvBool("KALSHI_QUOTE_ENABLED", false)
	c.ConfirmParallel = getenvBool("KALSHI_CONFIRM_PARALLEL", true)

	if c.DBURL == "" {
		return nil, fmt.Errorf("DATABASE_URL is required — set it in .env (e.g. postgres://user:pass@host:5432/dbname?sslmode=disable)")
	}
	if c.RedisURL == "" {
		c.RedisURL = "redis://localhost:6379"
	}

	if c.Strategy == "" {
		c.Strategy = "noop"
	}

	if c.ShardFactor == 0 {
		c.ShardFactor = getenvInt("KALSHI_COMM_SHARD_FACTOR", 0)
	}
	if c.ShardKey == 0 {
		c.ShardKey = getenvInt("KALSHI_COMM_SHARD_KEY", 0)
	}
	c.InProcessSharding = getenvBool("KALSHI_IN_PROCESS_SHARDING", false)


	if !c.DryRun && c.QuoteEnabled && c.Strategy == "fixed" {
		if c.FixedYesBid == "" || c.FixedNoBid == "" {
			return nil, fmt.Errorf("KALSHI_FIXED_YES_BID and KALSHI_FIXED_NO_BID are required when strategy=fixed and quoting is enabled")
		}
	}

	return c, nil
}

func getenvBool(key string, def bool) bool {
	s := strings.TrimSpace(os.Getenv(key))
	if s == "" {
		return def
	}
	b, err := strconv.ParseBool(s)
	if err != nil {
		return def
	}
	return b
}

func getenvInt(key string, def int) int {
	s := strings.TrimSpace(os.Getenv(key))
	if s == "" {
		return def
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return def
	}
	return n
}

func getenvInt64(key string, def int64) int64 {
	s := strings.TrimSpace(os.Getenv(key))
	if s == "" {
		return def
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return def
	}
	return n
}
