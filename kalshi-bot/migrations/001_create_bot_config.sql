-- Migration: Create bot_config table and seed initial limits
CREATE TABLE IF NOT EXISTS bot_config (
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
