-- Kalshi RFQ Bot Database Schema

-- ALL INCOMING RFQS
CREATE TABLE rfq_log (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    -- TEXT, not UUID: Kalshi sends opaque string IDs (e.g. 'rfq_abc123'), not RFC 4122 UUIDs.
    -- A UUID column would reject any non-UUID string with a Postgres type error.
    quote_req_id TEXT NOT NULL UNIQUE CHECK (char_length(quote_req_id) <= 128),
    received_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    sport TEXT NOT NULL,
    leg_count INTEGER NOT NULL,
    legs JSONB NOT NULL, -- [{event_ticker, market_ticker, side}]
    contracts_fp DECIMAL(10,2),
    target_cost_usd DECIMAL(10,2),
    requester_id TEXT,
    quoted BOOLEAN DEFAULT FALSE,
    skip_reason TEXT
);

CREATE INDEX idx_rfq_received ON rfq_log(received_at DESC);

-- ALL SUBMITTED QUOTES
CREATE TABLE quote_log (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    quote_id UUID NOT NULL UNIQUE,
    quote_req_id TEXT NOT NULL REFERENCES rfq_log(quote_req_id),
    submitted_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    yes_price_cents INTEGER NOT NULL,
    no_price_cents INTEGER NOT NULL,
    composite_prob DECIMAL(8,6),
    vig_applied INTEGER NOT NULL,
    status TEXT NOT NULL DEFAULT 'PENDING',
    accepted_side CHAR(1),
    status_updated_at TIMESTAMPTZ,
    latency_ms DECIMAL(8,2)
);

-- ALL CONFIRMED FILLS
CREATE TABLE fill_log (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    quote_id UUID NOT NULL REFERENCES quote_log(quote_id),
    quote_req_id TEXT NOT NULL CHECK (char_length(quote_req_id) <= 128), -- Back-reference for full traceability
    filled_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    sport TEXT NOT NULL,
    contracts_fp DECIMAL(10,2) NOT NULL,
    accepted_side TEXT NOT NULL, -- 'YES' or 'NO'
    cost_cents INTEGER NOT NULL, -- What buyer paid
    max_payout_cents INTEGER NOT NULL, -- Our max liability
    yes_price_cents INTEGER NOT NULL,
    no_price_cents INTEGER NOT NULL,
    legs JSONB NOT NULL,
    settled BOOLEAN DEFAULT FALSE,
    market_result TEXT, -- 'yes' or 'no' after settlement
    pnl_cents INTEGER, -- Populated after settlement
    confirmed_at TIMESTAMPTZ,
    market_ticker TEXT
);

CREATE INDEX idx_fill_sport ON fill_log(sport, filled_at DESC);
CREATE INDEX idx_fill_settled ON fill_log(settled, filled_at DESC);
CREATE INDEX idx_fill_quote_req ON fill_log(quote_req_id);

-- USER ACCEPTS AND CONFIRM OUTCOMES
CREATE TABLE quote_accept_log (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    quote_id UUID NOT NULL UNIQUE,
    quote_req_id TEXT NOT NULL CHECK (char_length(quote_req_id) <= 128),
    sport TEXT NOT NULL,
    accepted_side TEXT NOT NULL,
    contracts_fp DECIMAL(10,2),
    is_hvm BOOLEAN NOT NULL DEFAULT FALSE,
    status TEXT NOT NULL DEFAULT 'accepted',
    fail_reason TEXT,
    accepted_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    confirmed_at TIMESTAMPTZ,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_quote_accept_accepted_at ON quote_accept_log(accepted_at DESC);
CREATE INDEX idx_quote_accept_status ON quote_accept_log(status, accepted_at DESC);

-- DAILY SUMMARY
CREATE TABLE daily_pnl (
    date DATE NOT NULL,
    sport TEXT NOT NULL,
    rfqs_received INTEGER DEFAULT 0,
    quotes_sent INTEGER DEFAULT 0,
    fills_count INTEGER DEFAULT 0,
    total_wagered_cents BIGINT DEFAULT 0,
    total_liability_cents BIGINT DEFAULT 0,
    gross_pnl_cents BIGINT,
    win_rate_pct DECIMAL(5,2),
    avg_latency_ms DECIMAL(8,2),
    UNIQUE(date, sport)
);

-- ADMIN CONFIGURATION TABLE
CREATE TABLE bot_config (
    key TEXT PRIMARY KEY,
    value TEXT NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Seed initial limits and pricing configurations
INSERT INTO bot_config (key, value) VALUES
('config:limit:leg', '1500'),
('config:limit:sport', '2000'),
('config:limit:daily', '3000'),
('config:vig:leg:1', '0'),
('config:vig:leg:2', '0'),
('config:vig:leg:3', '0'),
('config:vig:leg:4', '0'),
('circuit:global', 'OK')
ON CONFLICT (key) DO NOTHING;

-- ADMIN USERS TABLE
CREATE TABLE IF NOT EXISTS admin_users (
    id SERIAL PRIMARY KEY,
    email TEXT UNIQUE NOT NULL,
    password_hash TEXT NOT NULL,
    role TEXT DEFAULT 'operator',
    is_active BOOLEAN DEFAULT TRUE,
    last_login TIMESTAMP WITH TIME ZONE,
    created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP
);

INSERT INTO admin_users (email, password_hash, role)
VALUES 
('demo@kalshi.com', 'kalshi@demo', 'admin'),
('admin@kalshi.com', 'kalshi@admin', 'admin')
ON CONFLICT (email) DO NOTHING;

-- BALANCE SNAPSHOTS & LEDGER TABLES
CREATE TABLE IF NOT EXISTS balance_snapshots (
    id SERIAL PRIMARY KEY,
    timestamp TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    exchange_balance_cents BIGINT NOT NULL,
    active_margin_cents BIGINT NOT NULL,
    event_type VARCHAR(50) NOT NULL -- 'startup', 'midnight', 'deposit', 'withdrawal'
);

CREATE INDEX IF NOT EXISTS idx_balance_snapshots_timestamp ON balance_snapshots(timestamp DESC);

CREATE TABLE IF NOT EXISTS fund_transfers (
    id SERIAL PRIMARY KEY,
    timestamp TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    amount_cents BIGINT NOT NULL,       -- positive for deposits, negative for withdrawals
    transfer_type VARCHAR(20) NOT NULL -- 'deposit', 'withdrawal'
);

CREATE INDEX IF NOT EXISTS idx_fund_transfers_timestamp ON fund_transfers(timestamp DESC);
