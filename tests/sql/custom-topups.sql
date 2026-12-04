\ir /migrations/013_custom_topups.sql

-- New prices credit exactly their CNY value, while the old pack contract remains valid.
do $fixture$
declare previous bigint; result jsonb;
begin
  previous := public.credit_balance_units('11111111-1111-4111-8111-111111111111');
  result := public.apply_stripe_payment('11111111-1111-4111-8111-111111111111',
    'evt_custom_min', 'cs_custom_min', 'wallet_cny_500', 500, 'cny', 50);
  perform fixture.assert_true(result->>'idempotent' = 'false');
  result := public.apply_stripe_payment('11111111-1111-4111-8111-111111111111',
    'evt_custom_min', 'cs_custom_min', 'wallet_cny_500', 500, 'cny', 50);
  perform fixture.assert_true(result->>'idempotent' = 'true');
  perform fixture.assert_true(public.credit_balance_units('11111111-1111-4111-8111-111111111111') = previous + 500000000);
  perform public.apply_stripe_payment('11111111-1111-4111-8111-111111111111',
    'evt_custom_max', 'cs_custom_max', 'wallet_cny_99999900', 99999900, 'cny', 9999990);
end;
$fixture$;
select fixture.assert_error($q$select public.apply_stripe_payment('11111111-1111-4111-8111-111111111111',
  'evt_below_min', 'cs_below_min', 'wallet_cny_400', 400, 'cny', 40)$q$, 'P0001');
select fixture.assert_error($q$select public.apply_stripe_payment('11111111-1111-4111-8111-111111111111',
  'evt_fraction', 'cs_fraction', 'wallet_cny_501', 501, 'cny', 50)$q$, 'P0001');
select fixture.assert_error($q$select public.apply_stripe_payment('11111111-1111-4111-8111-111111111111',
  'evt_wrong_credit', 'cs_wrong_credit', 'wallet_cny_500', 500, 'cny', 500)$q$, 'P0001');
select fixture.assert_error($q$select public.apply_stripe_payment('11111111-1111-4111-8111-111111111111',
  'evt_wrong_currency', 'cs_wrong_currency', 'wallet_cny_500', 500, 'usd', 50)$q$, 'P0001');
select fixture.assert_error($q$select public.apply_stripe_payment('11111111-1111-4111-8111-111111111111',
  'evt_over_max', 'cs_over_max', 'wallet_cny_100000000', 100000000, 'cny', 10000000)$q$, 'P0001');
select fixture.assert_error($q$select public.apply_stripe_payment('11111111-1111-4111-8111-111111111111',
  'evt_replay_changed', 'cs_custom_min', 'wallet_cny_1000', 1000, 'cny', 100)$q$, 'P0001');
select fixture.assert_true(not has_function_privilege('anon', 'public.apply_stripe_payment(uuid,text,text,text,integer,text,integer)', 'EXECUTE'));
select fixture.assert_true(not has_function_privilege('authenticated', 'public.apply_stripe_payment(uuid,text,text,text,integer,text,integer)', 'EXECUTE'));
select fixture.assert_true(has_function_privilege('service_role', 'public.apply_stripe_payment(uuid,text,text,text,integer,text,integer)', 'EXECUTE'));
