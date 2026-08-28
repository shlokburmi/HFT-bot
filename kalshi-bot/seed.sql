-- Seed script for full analytics testing
DO $$ 
DECLARE
  v_rfq1 uuid;
  v_rfq2 uuid;
  v_rfq3 uuid;
  v_quote1 uuid;
  v_quote2 uuid;
  v_quote3 uuid;
BEGIN
  -- Cleanup old test data to avoid unique constraint errors if re-running
  DELETE FROM fill_log WHERE quote_id IN (SELECT quote_id FROM quote_log WHERE status = 'TEST_SEED');
  DELETE FROM quote_log WHERE status = 'TEST_SEED';
  DELETE FROM rfq_log WHERE skip_reason = 'TEST_SEED';
  DELETE FROM daily_pnl WHERE sport = 'TEST_SEED';

  -- 1. Insert multiple daily PNL points for a nice chart (Last 14 days)
  FOR i IN 1..14 LOOP
    INSERT INTO daily_pnl (date, sport, gross_pnl_cents, total_wagered_cents)
    VALUES (CURRENT_DATE - i * INTERVAL '1 day', 'TEST_SEED', (RANDOM() * 10000 - 2000)::int, (RANDOM() * 50000 + 10000)::int);
  END LOOP;

  -- 2. Insert real-looking fills for win rate stats
  FOR i IN 1..20 LOOP
    v_rfq1 := gen_random_uuid();
    v_quote1 := gen_random_uuid();
    
    INSERT INTO rfq_log (quote_req_id, sport, leg_count, legs, quoted, skip_reason) 
    VALUES (v_rfq1, 'NBA', 1, '[]', true, 'TEST_SEED');

    INSERT INTO quote_log (quote_id, quote_req_id, yes_price_cents, no_price_cents, vig_applied, status) 
    VALUES (v_quote1, v_rfq1, 50, 50, 5, 'TEST_SEED');

    INSERT INTO fill_log (quote_id, quote_req_id, sport, contracts_fp, accepted_side, cost_cents, max_payout_cents, yes_price_cents, no_price_cents, legs, pnl_cents, settled)
    VALUES 
    (v_quote1, v_rfq1, CASE WHEN i % 2 = 0 THEN 'NBA' ELSE 'NFL' END, 10, 'Y', 500, 1000, 50, 50, '[]', 
     CASE WHEN RANDOM() > 0.4 THEN 500 ELSE -500 END, -- 60% win rate
     true);
  END LOOP;

END $$;
