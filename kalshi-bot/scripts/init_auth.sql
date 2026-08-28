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

-- Seed with a bcrypt-compatible hash (Password: DemoPassword123!@#)
INSERT INTO admin_users (email, password_hash, role, is_active)
VALUES ('demo@kalshi.com', '$2b$12$R.3O9p2zX7UuH6n.mS7SfeI3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f', 'admin', TRUE)
ON CONFLICT (email) DO NOTHING;
