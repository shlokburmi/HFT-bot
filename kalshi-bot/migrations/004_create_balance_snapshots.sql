-- Create balance snapshots table
CREATE TABLE IF NOT EXISTS balance_snapshots (
    id SERIAL PRIMARY KEY,
    timestamp TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    exchange_balance_cents BIGINT NOT NULL,
    active_margin_cents BIGINT NOT NULL,
    event_type VARCHAR(50) NOT NULL -- 'startup', 'midnight', 'deposit', 'withdrawal'
);

CREATE INDEX IF NOT EXISTS idx_balance_snapshots_timestamp ON balance_snapshots(timestamp DESC);

-- Create manual fund transfers table
CREATE TABLE IF NOT EXISTS fund_transfers (
    id SERIAL PRIMARY KEY,
    timestamp TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    amount_cents BIGINT NOT NULL,       -- positive for deposits, negative for withdrawals
    transfer_type VARCHAR(20) NOT NULL -- 'deposit', 'withdrawal'
);

CREATE INDEX IF NOT EXISTS idx_fund_transfers_timestamp ON fund_transfers(timestamp DESC);
