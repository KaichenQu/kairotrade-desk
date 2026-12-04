\ir /migrations/012_payment_presentment.sql

-- One converted-currency checkout retains its original CNY credit and one receipt.
select public.apply_stripe_payment_with_presentment('11111111-1111-4111-8111-111111111111',
  'evt_fx_fixture', 'cs_fx_fixture', 'pack_300', 3000, 'cny', 300, 451, 'usd');
select public.apply_stripe_payment_with_presentment('11111111-1111-4111-8111-111111111111',
  'evt_fx_fixture', 'cs_fx_fixture', 'pack_300', 3000, 'cny', 300, 451, 'usd');
select fixture.assert_true((select presentment_amount = 451 and presentment_currency = 'usd' and amount = 3000 and currency = 'cny'
  from public.payment_receipts where session_id = 'cs_fx_fixture'));
select fixture.assert_error($q$select public.apply_stripe_payment_with_presentment('11111111-1111-4111-8111-111111111111',
  'evt_fx_retry', 'cs_fx_fixture', 'pack_300', 3000, 'cny', 300, 999, 'usd')$q$, 'P0001');
select fixture.assert_error($q$select public.apply_stripe_payment_with_presentment('11111111-1111-4111-8111-111111111111',
  'evt_fx_bad', 'cs_fx_bad', 'pack_300', 3000, 'cny', 300, -1, 'usd')$q$, 'P0001');
select fixture.assert_true(not has_function_privilege('anon', 'public.apply_stripe_payment_with_presentment(uuid,text,text,text,integer,text,integer,bigint,text)', 'EXECUTE'));
select fixture.assert_true(not has_function_privilege('authenticated', 'public.apply_stripe_payment_with_presentment(uuid,text,text,text,integer,text,integer,bigint,text)', 'EXECUTE'));
select fixture.assert_true(has_function_privilege('service_role', 'public.apply_stripe_payment_with_presentment(uuid,text,text,text,integer,text,integer,bigint,text)', 'EXECUTE'));

\ir /fixtures/custom-topups.sql
