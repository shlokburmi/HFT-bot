import { Pool } from 'pg';

const pool = new Pool({
  connectionString: process.env.DATABASE_URL || 'postgres://apex:apex_secure_2026@localhost:5433/rfqbot?sslmode=disable',
});

export default pool;
