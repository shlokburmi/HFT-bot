-- Track user accepts and confirm outcomes for dashboard visibility
CREATE TABLE IF NOT EXISTS quote_accept_log (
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

CREATE INDEX IF NOT EXISTS idx_quote_accept_accepted_at ON quote_accept_log(accepted_at DESC);
CREATE INDEX IF NOT EXISTS idx_quote_accept_status ON quote_accept_log(status, accepted_at DESC);
