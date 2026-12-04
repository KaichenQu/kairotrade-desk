\set ON_ERROR_STOP on
-- Runs only after the legacy 010 concurrency fixture in the same disposable DB.
-- The legacy race intentionally leaves unstarted holds. Reconcile them before
-- exercising the production cutover guard; started work must never be cleared.
do $reconcile$
declare r public.credit_reservations%rowtype;
begin
  for r in select * from public.credit_reservations where state in ('reserved', 'started', 'review') loop
    if r.state <> 'reserved' then raise exception 'Unexpected in-flight fixture work'; end if;
    perform public.finish_usage(r.user_id, r.id, 'failed', 0);
  end loop;
end;
$reconcile$;
-- Metered cutover preserves every old ledger/receipt and starts a separate
-- exact-unit debit stream. The guard must see no active reservations here.
\ir /migrations/011_metered_flash.sql
select fixture.assert_true(public.get_balance('11111111-1111-4111-8111-111111111111') = 296);
select fixture.assert_true((public.get_credit_state('11111111-1111-4111-8111-111111111111', 200)->>'balanceUnits')::bigint = 2960000000);
insert into public.daily_usage(user_id, day, question_calls_used)
  values ('11111111-1111-4111-8111-111111111111', (clock_timestamp() at time zone 'UTC')::date, 10)
  on conflict (user_id, day) do update set question_calls_used = 10;
set role service_role;
select fixture.assert_error($q$select public.reserve_usage('11111111-1111-4111-8111-111111111111',
  gen_random_uuid(), 'question', 3, 200, 2)$q$, 'P0001');
select fixture.assert_error($q$select public.reserve_usage('11111111-1111-4111-8111-111111111111',
  gen_random_uuid(), 'fixed', 3, 0, 2)$q$, 'P0001');

-- Existing daily grants still count one completed response, regardless of cost.
select fixture.assert_true(public.reserve_metered_question('44444444-4444-4444-8444-444444444444',
  'ffffffff-ffff-4fff-8fff-fffffffffff1', 1200000)->>'withinFree' = 'true');
select fixture.assert_true(public.start_usage('44444444-4444-4444-8444-444444444444', 'ffffffff-ffff-4fff-8fff-fffffffffff1'));
select fixture.assert_true(public.finish_metered_question('44444444-4444-4444-8444-444444444444',
  'ffffffff-ffff-4fff-8fff-fffffffffff1', 'succeeded', 4206)->>'chargedUnits' = '0');
select fixture.assert_true(public.get_credit_state('44444444-4444-4444-8444-444444444444', 200)->>'freeQuestionsRemaining' = '0');

-- Paid settlement deducts actual units, releases the unused hold, and is
-- idempotent. The next legacy note import sees that fractional debit.
select fixture.assert_true(public.reserve_metered_question('11111111-1111-4111-8111-111111111111',
  'ffffffff-ffff-4fff-8fff-fffffffffff2', 2000000)->>'withinFree' = 'false');
select fixture.assert_true((public.get_credit_state('11111111-1111-4111-8111-111111111111', 200)->>'reservedUnits')::bigint = 2000000);
select fixture.assert_true(public.start_usage('11111111-1111-4111-8111-111111111111', 'ffffffff-ffff-4fff-8fff-fffffffffff2'));
select fixture.assert_true(public.finish_metered_question('11111111-1111-4111-8111-111111111111',
  'ffffffff-ffff-4fff-8fff-fffffffffff2', 'succeeded', 4206)->>'chargedUnits' = '4206');
select fixture.assert_true(public.finish_metered_question('11111111-1111-4111-8111-111111111111',
  'ffffffff-ffff-4fff-8fff-fffffffffff2', 'succeeded', 4206)->>'chargedUnits' = '4206');
select fixture.assert_true((public.get_credit_state('11111111-1111-4111-8111-111111111111', 200)->>'balanceUnits')::bigint = 2959995794);
select fixture.assert_error($q$select public.finish_metered_question('11111111-1111-4111-8111-111111111111',
  'ffffffff-ffff-4fff-8fff-fffffffffff2', 'succeeded', 4207)$q$, 'P0001');
select fixture.assert_error($q$select public.finish_usage('11111111-1111-4111-8111-111111111111',
  'ffffffff-ffff-4fff-8fff-fffffffffff2', 'succeeded', 1)$q$, 'P0001');

-- A held maximum is released on failure without a unit debit.
select fixture.assert_true(public.reserve_metered_question('11111111-1111-4111-8111-111111111111',
  'ffffffff-ffff-4fff-8fff-fffffffffff3', 2000000)->>'allowed' = 'true');
select fixture.assert_true(public.start_usage('11111111-1111-4111-8111-111111111111', 'ffffffff-ffff-4fff-8fff-fffffffffff3'));
select fixture.assert_true(public.finish_metered_question('11111111-1111-4111-8111-111111111111',
  'ffffffff-ffff-4fff-8fff-fffffffffff3', 'failed', 0)->>'chargedUnits' = '0');
select fixture.assert_true((public.get_credit_state('11111111-1111-4111-8111-111111111111', 200)->>'balanceUnits')::bigint = 2959995794);
reset role;
select fixture.assert_true((select count(*) from public.credit_unit_ledger
  where user_id = '11111111-1111-4111-8111-111111111111') = 1);
\ir /fixtures/payment-presentment.sql

\ir /migrations/014_schema_version.sql
select fixture.assert_true(public.schema_version() = 14);
select fixture.assert_true(not has_function_privilege('anon', 'public.schema_version()', 'EXECUTE'));
select fixture.assert_true(not has_function_privilege('authenticated', 'public.schema_version()', 'EXECUTE'));
select fixture.assert_true(has_function_privilege('service_role', 'public.schema_version()', 'EXECUTE'));
delete from public.schema_migrations where version = 13;
select fixture.assert_true(public.schema_version() = 12);
insert into public.schema_migrations(version) values (13);

\ir /migrations/015_hold_reconciliation.sql
\ir /fixtures/daily-free-five.sql
