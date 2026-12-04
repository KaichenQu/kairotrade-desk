\set ON_ERROR_STOP on
-- Runs after 015 in the disposable accounting database, with real legacy usage.
select fixture.assert_true(public.schema_version() = 15);
create table fixture.daily_transition(account uuid, used integer, hold_id uuid);
insert into fixture.daily_transition select gen_random_uuid(), n, gen_random_uuid() from generate_series(5, 10) n;
insert into auth.users(id, email) select account, account || '@example.test' from fixture.daily_transition;
insert into public.daily_usage(user_id, day, question_calls_used)
  select account, (clock_timestamp() at time zone 'UTC')::date, used from fixture.daily_transition;
insert into public.credit_reservations(id, user_id, kind, source, quota_day, maximum_pips, maximum_units, state)
  select hold_id, account, 'metered_question', 'question_free', (clock_timestamp() at time zone 'UTC')::date,
    1, 1200000, 'started' from fixture.daily_transition;
-- Replacement must preserve signatures, privileges and SECURITY DEFINER settings.
create table fixture.daily_function_contract as
  select p.oid, p.proacl, p.prosecdef, p.proconfig, pg_get_functiondef(p.oid) definition
  from pg_proc p join pg_namespace n on n.oid = p.pronamespace where n.nspname = 'public';
\ir /migrations/016_daily_free_five.sql
select fixture.assert_true(public.schema_version() = 16);
select fixture.assert_true(not exists(select 1 from fixture.daily_function_contract c
  join pg_proc p on p.oid = c.oid where p.proacl is distinct from c.proacl
    or p.prosecdef is distinct from c.prosecdef or p.proconfig is distinct from c.proconfig));
select fixture.assert_true(not exists(select 1 from fixture.daily_function_contract c
  join pg_proc p on p.oid = c.oid where p.proname not in ('reserve_metered_question', 'reserve_usage', 'get_credit_state')
    and pg_get_functiondef(p.oid) <> c.definition));
do $transition$
declare c record; state jsonb; op uuid;
begin
  for c in select * from fixture.daily_transition loop
    execute 'set local role service_role';
    state := public.get_credit_state(c.account, 200);
    perform fixture.assert_true(state->>'dailyFreeQuestionsLimit' = '5' and state->>'freeQuestionsRemaining' = '0');
    perform fixture.assert_true(state->>'welcomeQuestionsRemaining' = '100' and state->>'freeDeepseekRemaining' = '200');
    -- Work started before migration still settles exactly once above the new cap.
    perform public.finish_metered_question(c.account, c.hold_id, 'succeeded', 4206);
    perform public.finish_metered_question(c.account, c.hold_id, 'succeeded', 4206);
    op := gen_random_uuid();
    perform fixture.assert_true(public.reserve_metered_question(c.account, op, 1200000)->>'withinFree' = 'true');
    reset role;
    perform fixture.assert_true((select source = 'welcome_question' from public.credit_reservations where id = op));
    perform fixture.assert_true((select question_calls_used = c.used + 1 from public.daily_usage
      where user_id = c.account and day = (clock_timestamp() at time zone 'UTC')::date));
    execute 'set local role service_role';
    perform public.finish_metered_question(c.account, op, 'failed', 0);
    reset role;
  end loop;
end;
$transition$;

-- Five settled responses consume the UTC grant; the sixth uses welcome or paid.
do $allowance$
declare uid uuid; op uuid; i integer; gift boolean; state jsonb;
begin
  foreach gift in array array[true, false] loop
    uid := gen_random_uuid();
    insert into auth.users(id, email) values (uid, uid || '@example.test');
    if not gift then delete from public.welcome_question_grants where user_id = uid; end if;
    insert into public.credit_ledger(user_id, delta, reason) values (uid, 1, 'fixture');
    -- Yesterday's UTC use must not reduce today's grant.
    insert into public.daily_usage(user_id, day, question_calls_used)
      values (uid, (clock_timestamp() at time zone 'UTC')::date - 1, 10);
    execute 'set local role service_role';
    state := public.get_credit_state(uid, 200);
    perform fixture.assert_true(state->>'freeQuestionsRemaining' = '5');
    -- Failed work returns its free slot.
    op := gen_random_uuid();
    perform fixture.assert_true(public.reserve_metered_question(uid, op, 1200000)->>'withinFree' = 'true');
    perform fixture.assert_true(public.get_credit_state(uid, 200)->>'freeQuestionsRemaining' = '4');
    perform public.finish_metered_question(uid, op, 'failed', 0);
    perform fixture.assert_true(public.get_credit_state(uid, 200)->>'freeQuestionsRemaining' = '5');
    for i in 1..5 loop
      op := gen_random_uuid();
      perform fixture.assert_true(public.reserve_metered_question(uid, op, 1200000)->>'withinFree' = 'true');
      perform fixture.assert_true(public.start_usage(uid, op));
      perform fixture.assert_true(public.finish_metered_question(uid, op, 'succeeded', 4206)->>'chargedUnits' = '0');
      perform public.finish_metered_question(uid, op, 'succeeded', 4206);
    end loop;
    state := public.get_credit_state(uid, 200);
    perform fixture.assert_true(state->>'freeQuestionsRemaining' = '0' and state->>'freeDeepseekRemaining' = '200');
    op := gen_random_uuid();
    perform fixture.assert_true(public.reserve_metered_question(uid, op, 1200000)->>'withinFree' = gift::text);
    reset role;
    perform fixture.assert_true((select source = case when gift then 'welcome_question' else 'paid' end
      from public.credit_reservations where id = op));
    execute 'set local role service_role';
    perform fixture.assert_true(public.start_usage(uid, op));
    perform fixture.assert_true((public.finish_metered_question(uid, op, 'succeeded', 4206)->>'chargedUnits')::bigint =
      case when gift then 0 else 4206 end);
    state := public.get_credit_state(uid, 200);
    perform fixture.assert_true((state->>'welcomeQuestionsRemaining')::integer = case when gift then 99 else 0 end);
    reset role;
    perform fixture.assert_true(public.credit_balance_units(uid) = case when gift then 10000000 else 9995794 end);
    perform fixture.assert_true((select question_calls_used = 5 from public.daily_usage
      where user_id = uid and day = (clock_timestamp() at time zone 'UTC')::date));
  end loop;
end;
$allowance$;
\echo PASS daily free five: 6 migration states, 2 sixth-question fallbacks, UTC reset, refunds, replay and function contracts
