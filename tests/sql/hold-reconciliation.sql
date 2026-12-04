\set ON_ERROR_STOP on
select fixture.assert_true(public.schema_version() = 16);
create table fixture.hold_cases(account uuid, hold_id uuid, kind text, source text, outcome text);
insert into fixture.hold_cases
select gen_random_uuid(), gen_random_uuid(), k.kind, s.source, o.outcome
from (values ('fixed'), ('note_import'), ('question'), ('metered_question')) k(kind)
cross join (values ('paid'), ('free'), ('import_free'), ('question_free'), ('welcome_question')) s(source)
cross join (values ('charged'), ('released')) o(outcome)
where (k.kind = 'fixed' and s.source in ('paid', 'free'))
   or (k.kind = 'note_import' and s.source in ('paid', 'import_free'))
   or (k.kind in ('question', 'metered_question') and s.source in ('paid', 'question_free', 'welcome_question'));
insert into auth.users(id, email) select account, account || '@example.test' from fixture.hold_cases;
insert into public.credit_ledger(user_id, delta, reason) select account, 100, 'fixture' from fixture.hold_cases;
insert into public.user_settings(user_id, ai_import_count) select account, 1 from fixture.hold_cases;
insert into public.daily_usage(user_id, day, deepseek_pips_used, question_calls_used)
  select account, '2026-01-01', 5, 4 from fixture.hold_cases;
insert into public.credit_reservations(id, user_id, kind, source, quota_day, maximum_pips, maximum_units,
  state, created_at, updated_at)
select hold_id, account, kind, source, '2026-01-01', case when kind = 'metered_question' then 1 else 3 end,
  case when kind = 'metered_question' then 4206 end,
  case when outcome = 'charged' then 'started' else 'review' end,
  now() - interval '3 days', now() - interval '2 days' from fixture.hold_cases;
-- An expired never-started neighbor must stay untouched, even during settlement.
insert into public.credit_reservations(id, user_id, kind, source, quota_day, maximum_pips, expires_at, created_at, updated_at)
select gen_random_uuid(), account, 'fixed', 'paid', '2026-01-01', 1,
  now() - interval '1 day', now() - interval '3 days', now() - interval '3 days' from fixture.hold_cases;
-- Old creation alone does not mean stale activity.
insert into public.credit_reservations(id, user_id, kind, source, quota_day, maximum_pips, state, created_at)
select gen_random_uuid(), account, 'fixed', 'paid', '2026-01-01', 1, 'review', now() - interval '3 days'
  from fixture.hold_cases limit 1;
create table fixture.hold_snapshot as select to_jsonb(r) value from public.credit_reservations r;
set role service_role;
select fixture.assert_true((select count(*) from public.report_stuck_holds(interval '1 day')) = 20);
select fixture.assert_error($q$select public.report_stuck_holds(null)$q$, 'P0001');
select fixture.assert_error($q$select public.report_stuck_holds(interval '0')$q$, 'P0001');
select fixture.assert_error($q$select public.report_stuck_holds(interval '-1 second')$q$, 'P0001');
reset role;
select fixture.assert_true(not exists(
  (select value from fixture.hold_snapshot except select to_jsonb(r) from public.credit_reservations r)
  union all (select to_jsonb(r) from public.credit_reservations r except select value from fixture.hold_snapshot)));
select fixture.assert_true((select count(*) from public.report_stuck_holds(interval '1 day') h
  join fixture.hold_cases c on c.hold_id = h.hold_id
  where h.account = c.account and h.kind = c.kind and h.source = c.source
    and h.units = case when c.kind = 'metered_question' then 4206 else 30000000 end
    and h.created_at < h.last_event) = 20);

-- Every browser principal is denied both RPCs and the audit table, including own IDs.
do $$ declare browser text; query text;
begin
  foreach browser in array array['anon', 'authenticated'] loop
    execute format('set local role %I', browser);
    foreach query in array array[
      $q$select public.report_stuck_holds(interval '1 day')$q$,
      $q$select public.settle_hold(gen_random_uuid(), 'released', 'browser')$q$,
      $q$select * from public.credit_hold_settlements$q$,
      $q$delete from public.credit_hold_settlements$q$] loop
      perform fixture.assert_error(query, '42501');
    end loop;
    reset role;
  end loop;
end; $$;
set role service_role;
select fixture.assert_error($q$select * from public.credit_hold_settlements$q$, '42501');
select fixture.assert_error($q$delete from public.credit_hold_settlements$q$, '42501');
select fixture.assert_error($q$select public.settle_hold(gen_random_uuid(), 'charged', 'unknown')$q$, 'P0001');
select fixture.assert_error($q$select public.settle_hold(gen_random_uuid(), 'other', 'unknown')$q$, 'P0001');
select fixture.assert_error($q$select public.settle_hold(null, 'released', 'unknown')$q$, 'P0001');
select fixture.assert_error($q$select public.settle_hold(gen_random_uuid(), 'released', '  ')$q$, 'P0001');
reset role;

do $$ declare c record; result jsonb; repeated jsonb; expected bigint;
begin
  for c in select * from fixture.hold_cases loop
    perform set_config('kairo.hold_operator', 'fixture-operator', true);
    execute 'set local role service_role';
    result := public.settle_hold(c.hold_id, c.outcome, 'Verified provider evidence');
    repeated := public.settle_hold(c.hold_id, c.outcome, 'Verified provider evidence');
    perform fixture.assert_true(result = repeated);
    perform fixture.assert_error(format('select public.settle_hold(%L, %L, %L)', c.hold_id,
      case when c.outcome = 'charged' then 'released' else 'charged' end, 'Verified provider evidence'), 'P0001');
    perform fixture.assert_error(format('select public.settle_hold(%L, %L, %L)', c.hold_id, c.outcome, 'Different evidence'), 'P0001');
    reset role;
    expected := case when c.outcome = 'charged' and c.source = 'paid'
      then case when c.kind = 'metered_question' then 4206 else 30000000 end else 0 end;
    perform fixture.assert_true((result->>'charged_units')::bigint = expected);
    perform fixture.assert_true((select result->>'prior_state' = s.value->>'state'
      and (result->>'prior_updated_at')::timestamptz = (s.value->>'updated_at')::timestamptz
      from fixture.hold_snapshot s where s.value->>'id' = c.hold_id::text));
    perform fixture.assert_true(public.credit_balance_units(c.account) = 1000000000 - expected);
    perform fixture.assert_true((select count(*) from public.credit_hold_settlements a where a.hold_id = c.hold_id
      and a.actor->>'operator' = 'fixture-operator' and a.actor->>'role' = 'service_role'
      and a.actor->>'database_user' = session_user and a.settled_at is not null
      and a.prior_state = case when c.outcome = 'charged' then 'started' else 'review' end
      and a.prior_updated_at < a.settled_at) = 1);
    perform fixture.assert_true((select r.state = case when c.outcome = 'charged' then 'settled' else 'released' end
      and r.actual_pips = case when c.outcome = 'charged' and c.kind <> 'metered_question' then 3 else 0 end
      and r.actual_units is not distinct from case when c.kind = 'metered_question'
        then case when c.outcome = 'charged' then 4206::bigint else 0::bigint end end
      from public.credit_reservations r where r.id = c.hold_id));
    perform fixture.assert_true((select d.deepseek_pips_used = 5 + case when c.outcome = 'charged' and c.kind = 'fixed' then 3 else 0 end
      and d.question_calls_used = 4 + case when c.outcome = 'charged' and c.source = 'question_free' then 1 else 0 end
      from public.daily_usage d where d.user_id = c.account and d.day = '2026-01-01'));
    perform fixture.assert_true((select g.questions_used = case when c.outcome = 'charged' and c.source = 'welcome_question' then 1 else 0 end
      from public.welcome_question_grants g where g.user_id = c.account));
    perform fixture.assert_true((select u.ai_import_count = 1 + case when c.outcome = 'charged' and c.source = 'import_free' then 1 else 0 end
      from public.user_settings u where u.user_id = c.account));
  end loop;
end; $$;
select fixture.assert_true((select count(*) from public.credit_hold_settlements) = 20);
select fixture.assert_true(not exists(select 1 from fixture.hold_cases c join public.credit_reservations r
  on r.user_id = c.account where r.id <> c.hold_id and not exists(select 1 from fixture.hold_snapshot s where s.value = to_jsonb(r))));
select fixture.assert_true((select count(*) from public.report_stuck_holds(interval '1 day')) = 0);
-- A reserved operation and a normally finished operation cannot be manually overwritten.
select fixture.assert_error(format('select public.settle_hold(%L,%L,%L)',
  (select id from public.credit_reservations where state = 'reserved' limit 1), 'released', 'not started'), 'P0001');
select fixture.assert_error($q$select public.settle_hold('ffffffff-ffff-4fff-8fff-fffffffffff2','charged','already finished')$q$, 'P0001');
-- An impossible paid balance fails atomically: no audit and no terminal update.
do $$ declare target uuid;
begin
  select hold_id into target from fixture.hold_cases where kind = 'fixed' and source = 'paid' limit 1;
  update public.credit_reservations set state = 'review', actual_pips = null where id = target;
  delete from public.credit_hold_settlements where hold_id = target;
  insert into public.credit_ledger(user_id, delta, reason)
    select account, -1000, 'fixture' from fixture.hold_cases where hold_id = target;
  perform fixture.assert_error(format('select public.settle_hold(%L,%L,%L)', target, 'charged', 'insufficient'), 'P0001');
  perform fixture.assert_true(not exists(select 1 from public.credit_hold_settlements where hold_id = target));
  perform fixture.assert_true((select state = 'review' from public.credit_reservations where id = target));
end; $$;
\echo PASS hold reconciliation: report, 20 settlement policies, replay conflicts, atomic failure and role boundaries
