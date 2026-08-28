-- Create users table for Administrative Suite
CREATE TABLE IF NOT EXISTS admin_users (
    id SERIAL PRIMARY KEY,
    email TEXT UNIQUE NOT NULL,
    password_hash TEXT NOT NULL,
    role TEXT DEFAULT 'operator',
    is_active BOOLEAN DEFAULT TRUE,
    last_login TIMESTAMP WITH TIME ZONE,
    created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP
);

-- Seed with default operator account
INSERT INTO admin_users (email, password_hash, role)
VALUES ('demo@kalshi.com', 'kalshi@demo', 'admin')
ON CONFLICT (email) DO NOTHING;
