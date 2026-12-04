-- Fresh disposable PostgreSQL only, never an existing DB.
-- Migration 010 retains its historical 10-question limit; 016 is tested in daily-free-five.sql.
-- Mount all mirrored migrations at /migrations and run against kairo_atomic_fixture.
\set ON_ERROR_STOP on
set statement_timeout = '10s';
set lock_timeout = '3s';
do $$ begin
  if current_database() <> 'kairo_atomic_fixture' or exists(select 1 from pg_namespace where nspname = 'auth') then
    raise exception 'Disposable empty fixture database required';
  end if;
end $$;
create role anon nologin;
create role authenticated nologin;
create role service_role nologin bypassrls;
create schema auth;
create table auth.users(id uuid primary key, email text, email_confirmed_at timestamptz, raw_user_meta_data jsonb not null default '{}');
create function auth.uid() returns uuid language sql stable as $$
  select nullif(current_setting('request.jwt.claim.sub', true), '')::uuid;
$$;
grant usage on schema public, auth to anon, authenticated, service_role;
alter default privileges in schema public grant all on tables to anon, authenticated, service_role;
\ir /migrations/001_profiles.sql
\ir /migrations/002_user_data.sql
\ir /migrations/003_credits.sql
\ir /migrations/004_journal.sql
\ir /migrations/005_trade_notes.sql
\ir /migrations/006_rename_journal_toggle.sql
\ir /migrations/007_server_rpc_permissions.sql
\ir /migrations/008_atomic_usage.sql
\ir /migrations/009_daily_questions.sql
-- Match the deployed alias and verify that migration 010 preserves prior usage.
insert into auth.users(id, email) values
  ('90909090-9090-4090-8090-909090909090', 'legacy@example.test');
insert into public.daily_usage(user_id, day, question_calls_used) values
  ('90909090-9090-4090-8090-909090909090', (now() at time zone 'UTC')::date, 7);
alter table public.daily_usage rename column question_calls_used to research_calls_used;
do $alias$
declare signature regprocedure;
begin
  foreach signature in array array[
    'public.reserve_usage(uuid,uuid,text,integer,integer,integer)'::regprocedure,
    'public.finish_usage(uuid,uuid,text,integer)'::regprocedure,
    'public.get_credit_state(uuid,integer)'::regprocedure] loop
    execute replace(pg_get_functiondef(signature), 'question_calls_used', 'research_calls_used');
  end loop;
end;
$alias$;
\ir /migrations/010_welcome_questions.sql
do $preserved$
begin
  if (select question_calls_used from public.daily_usage
      where user_id = '90909090-9090-4090-8090-909090909090' and day = (now() at time zone 'UTC')::date) <> 7
     or exists(select 1 from public.welcome_question_grants
       where user_id = '90909090-9090-4090-8090-909090909090') then
    raise exception 'Legacy quota or grant eligibility changed';
  end if;
end;
$preserved$;
delete from auth.users where id = '90909090-9090-4090-8090-909090909090';
set statement_timeout = '10s';
create schema fixture;
grant usage on schema fixture to anon, authenticated, service_role;
create function fixture.assert_true(ok boolean) returns void language plpgsql as $$
begin if ok is distinct from true then raise exception 'Fixture assertion failed'; end if; end;
$$;
create function fixture.assert_error(sql text, code text) returns void language plpgsql as $$
begin
  begin execute sql;
  exception when others then
    if sqlstate = code then return; end if;
    raise;
  end;
  raise exception 'Expected fixture error %', code;
end;
$$;
insert into auth.users(id, email) values
  ('11111111-1111-4111-8111-111111111111', 'alice@example.test'),
  ('22222222-2222-4222-8222-222222222222', 'bob@example.test');
delete from public.welcome_question_grants where user_id in
  ('11111111-1111-4111-8111-111111111111', '22222222-2222-4222-8222-222222222222');
insert into public.credit_ledger(user_id, delta, reason) values
  ('11111111-1111-4111-8111-111111111111', 6, 'fixture');
insert into public.daily_usage(user_id, day, deepseek_pips_used) values
  ('11111111-1111-4111-8111-111111111111', (now() at time zone 'America/Los_Angeles')::date, 197);
insert into public.user_settings(user_id, ai_import_count) values ('22222222-2222-4222-8222-222222222222', 1);

set role service_role;
set search_path = pg_catalog;
select fixture.assert_true(public.reserve_usage('11111111-1111-4111-8111-111111111111', 'aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaa1', 'fixed', 3, 200, 2)->>'withinFree' = 'true');
select fixture.assert_true(public.reserve_usage('11111111-1111-4111-8111-111111111111', 'aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaa2', 'fixed', 3, 200, 2)->>'withinFree' = 'false');
select fixture.assert_true(public.reserve_usage('11111111-1111-4111-8111-111111111111', 'aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaa3', 'fixed', 3, 200, 2)->>'allowed' = 'true');
select fixture.assert_true(public.reserve_usage('11111111-1111-4111-8111-111111111111', 'aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaa4', 'fixed', 3, 200, 2)->>'allowed' = 'false');
select fixture.assert_true(public.start_usage('11111111-1111-4111-8111-111111111111', 'aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaa1'));
select fixture.assert_true(not public.start_usage('11111111-1111-4111-8111-111111111111', 'aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaa1'));
select fixture.assert_true(public.start_usage('11111111-1111-4111-8111-111111111111', 'aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaa2'));
select fixture.assert_true(public.finish_usage('11111111-1111-4111-8111-111111111111', 'aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaa1', 'succeeded', 3)->>'charged' = '0');
select fixture.assert_true(public.finish_usage('11111111-1111-4111-8111-111111111111', 'aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaa2', 'succeeded', 3)->>'charged' = '3');
select public.finish_usage('11111111-1111-4111-8111-111111111111', 'aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaa2', 'succeeded', 3);
select fixture.assert_true(public.get_balance('11111111-1111-4111-8111-111111111111') = 3);
select fixture.assert_true(public.get_credit_state('11111111-1111-4111-8111-111111111111', 200)->>'balance' = '0');
select public.finish_usage('11111111-1111-4111-8111-111111111111', 'aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaa3', 'failed', 0);
select fixture.assert_true(public.get_credit_state('11111111-1111-4111-8111-111111111111', 200)->>'balance' = '3');
select fixture.assert_true(public.reserve_usage('22222222-2222-4222-8222-222222222222', 'bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbb1', 'note_import', 20, 200, 2)->>'withinFree' = 'true');
select fixture.assert_true(public.reserve_usage('22222222-2222-4222-8222-222222222222', 'bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbb2', 'note_import', 20, 200, 2)->>'allowed' = 'false');
select public.start_usage('22222222-2222-4222-8222-222222222222', 'bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbb1');
select public.finish_usage('22222222-2222-4222-8222-222222222222', 'bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbb1', 'succeeded', 7);
select fixture.assert_true(public.reserve_usage('22222222-2222-4222-8222-222222222222', 'bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbb3', 'note_import', 20, 200, 2)->>'allowed' = 'false');

-- One payment can have multiple delivery events, but receives one ledger credit.
select public.apply_stripe_payment('11111111-1111-4111-8111-111111111111', 'evt_fixture_1', 'cs_fixture_1', 'pack_300', 3000, 'cny', 300);
select public.apply_stripe_payment('11111111-1111-4111-8111-111111111111', 'evt_fixture_1', 'cs_fixture_1', 'pack_300', 3000, 'cny', 300);
select public.apply_stripe_payment('11111111-1111-4111-8111-111111111111', 'evt_fixture_redelivery', 'cs_fixture_1', 'pack_300', 3000, 'cny', 300);
select fixture.assert_true(public.get_balance('11111111-1111-4111-8111-111111111111') = 303);
select fixture.assert_error($q$select public.apply_stripe_payment('11111111-1111-4111-8111-111111111111', 'evt_fixture_1', 'cs_other', 'pack_300', 3000, 'cny', 300)$q$, 'P0001');
select fixture.assert_error($q$insert into public.credit_ledger(user_id, delta, reason) values ('11111111-1111-4111-8111-111111111111', 999, 'forbidden')$q$, '42501');
select fixture.assert_error($q$select public.finish_usage('22222222-2222-4222-8222-222222222222', 'aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaa1', 'succeeded', 3)$q$, 'P0001');
reset role;

-- Existing accounts never acquire a grant on login or balance reads. A new
-- auth identity gets one immutable, server-created grant.
select fixture.assert_true(public.get_credit_state('11111111-1111-4111-8111-111111111111', 200)->>'welcomeQuestionsLimit' = '0');
insert into auth.users(id, email) values
  ('55555555-5555-4555-8555-555555555555', 'welcome@example.test'),
  ('66666666-6666-4666-8666-666666666666', 'other@example.test');
select fixture.assert_true((select count(*) from public.welcome_question_grants
  where user_id = '55555555-5555-4555-8555-555555555555') = 1);
update auth.users set raw_user_meta_data = '{"full_name":"Returning"}'
  where id = '55555555-5555-4555-8555-555555555555';
select fixture.assert_true((select count(*) from public.welcome_question_grants
  where user_id = '55555555-5555-4555-8555-555555555555') = 1);
insert into public.daily_usage(user_id, day, question_calls_used)
  values ('55555555-5555-4555-8555-555555555555', (now() at time zone 'UTC')::date, 10);
set role service_role;
select fixture.assert_true(public.get_credit_state('55555555-5555-4555-8555-555555555555', 200)->>'welcomeQuestionsRemaining' = '100');
select fixture.assert_true(public.reserve_usage('55555555-5555-4555-8555-555555555555',
  'eeeeeeee-eeee-4eee-8eee-eeeeeeeeeee1', 'question', 3, 200, 2)->>'withinFree' = 'true');
select fixture.assert_true(public.get_credit_state('55555555-5555-4555-8555-555555555555', 200)->>'welcomeQuestionsRemaining' = '99');
select fixture.assert_true(public.start_usage('55555555-5555-4555-8555-555555555555', 'eeeeeeee-eeee-4eee-8eee-eeeeeeeeeee1'));
select public.finish_usage('55555555-5555-4555-8555-555555555555', 'eeeeeeee-eeee-4eee-8eee-eeeeeeeeeee1', 'failed', 0);
select public.finish_usage('55555555-5555-4555-8555-555555555555', 'eeeeeeee-eeee-4eee-8eee-eeeeeeeeeee1', 'failed', 0);
select fixture.assert_true(public.get_credit_state('55555555-5555-4555-8555-555555555555', 200)->>'welcomeQuestionsRemaining' = '100');
do $welcome$
declare op uuid; i integer; result jsonb;
begin
  for i in 1..100 loop
    op := gen_random_uuid();
    result := public.reserve_usage('55555555-5555-4555-8555-555555555555', op, 'question', 3, 200, 2);
    perform fixture.assert_true(result->>'allowed' = 'true' and result->>'withinFree' = 'true');
    perform fixture.assert_true(public.start_usage('55555555-5555-4555-8555-555555555555', op));
    perform fixture.assert_true(public.finish_usage('55555555-5555-4555-8555-555555555555', op, 'succeeded', 3)->>'charged' = '0');
    perform fixture.assert_true(public.finish_usage('55555555-5555-4555-8555-555555555555', op, 'succeeded', 3)->>'charged' = '0');
  end loop;
end;
$welcome$;
select fixture.assert_true(public.reserve_usage('55555555-5555-4555-8555-555555555555',
  'eeeeeeee-eeee-4eee-8eee-eeeeeeeeeee2', 'question', 3, 200, 2)->>'allowed' = 'false');
select fixture.assert_true(public.get_credit_state('55555555-5555-4555-8555-555555555555', 200)->>'welcomeQuestionsRemaining' = '0');
select fixture.assert_true(public.get_credit_state('66666666-6666-4666-8666-666666666666', 200)->>'welcomeQuestionsRemaining' = '100');
reset role;
set role authenticated;
select fixture.assert_error($q$select * from public.welcome_question_grants$q$, '42501');
select fixture.assert_error($q$select public.grant_welcome_questions()$q$, '42501');
reset role;
reset search_path;

-- Never refund a started/unknown operation just because its deadline passed.
select public.reserve_usage('11111111-1111-4111-8111-111111111111', 'aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaa5', 'note_import', 20, 200, 0);
select public.start_usage('11111111-1111-4111-8111-111111111111', 'aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaa5');
select public.finish_usage('11111111-1111-4111-8111-111111111111', 'aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaa5', 'unknown', 0);
update public.credit_reservations set expires_at = now() - interval '1 day' where id = 'aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaa5';
select fixture.assert_true(public.get_credit_state('11111111-1111-4111-8111-111111111111', 200)->>'reservedBalance' = '20');
select public.finish_usage('11111111-1111-4111-8111-111111111111', 'aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaa5', 'succeeded', 7);
select fixture.assert_true(public.get_balance('11111111-1111-4111-8111-111111111111') = 296);

set role authenticated;
select fixture.assert_error($q$select public.reserve_usage('11111111-1111-4111-8111-111111111111', 'cccccccc-cccc-4ccc-8ccc-cccccccccccc', 'fixed', 3, 200, 2)$q$, '42501');
select fixture.assert_error($q$select public.apply_stripe_payment('11111111-1111-4111-8111-111111111111', 'forbidden', 'forbidden', 'pack_300', 3000, 'cny', 300)$q$, '42501');
reset role;
select fixture.assert_true(not exists(select 1 from public.credit_ledger group by user_id having sum(delta) < 0));

-- Questions share one UTC grant across chat and research. A failed request
-- returns its hold, retries settle once, and paid credits cover later calls.
insert into auth.users(id, email) values
  ('33333333-3333-4333-8333-333333333333', 'carol@example.test');
delete from public.welcome_question_grants where user_id = '33333333-3333-4333-8333-333333333333';
insert into public.credit_ledger(user_id, delta, reason) values
  ('33333333-3333-4333-8333-333333333333', 3, 'fixture');
insert into public.daily_usage(user_id, day, question_calls_used) values
  ('33333333-3333-4333-8333-333333333333', (now() at time zone 'UTC')::date - 1, 10);
set role service_role;
select fixture.assert_true(public.get_credit_state('33333333-3333-4333-8333-333333333333', 200)->>'freeQuestionsRemaining' = '10');
select fixture.assert_true(public.reserve_usage('33333333-3333-4333-8333-333333333333',
  'dddddddd-dddd-4ddd-8ddd-ddddddddddd1', 'question', 3, 200, 2)->>'withinFree' = 'true');
select fixture.assert_true(public.get_credit_state('33333333-3333-4333-8333-333333333333', 200)->>'freeQuestionsRemaining' = '9');
select fixture.assert_true(public.start_usage('33333333-3333-4333-8333-333333333333',
  'dddddddd-dddd-4ddd-8ddd-ddddddddddd1'));
select public.finish_usage('33333333-3333-4333-8333-333333333333',
  'dddddddd-dddd-4ddd-8ddd-ddddddddddd1', 'failed', 0);
select fixture.assert_true(public.get_credit_state('33333333-3333-4333-8333-333333333333', 200)->>'freeQuestionsRemaining' = '10');
do $questions$
declare op uuid; i integer; result jsonb;
begin
  for i in 1..10 loop
    op := gen_random_uuid();
    result := public.reserve_usage('33333333-3333-4333-8333-333333333333', op, 'question', 3, 200, 2);
    perform fixture.assert_true(result->>'withinFree' = 'true');
    perform fixture.assert_true(public.start_usage('33333333-3333-4333-8333-333333333333', op));
    perform fixture.assert_true(public.finish_usage('33333333-3333-4333-8333-333333333333', op, 'succeeded', 3)->>'charged' = '0');
    perform fixture.assert_true(public.finish_usage('33333333-3333-4333-8333-333333333333', op, 'succeeded', 3)->>'charged' = '0');
  end loop;
end;
$questions$;
select fixture.assert_true(public.get_credit_state('33333333-3333-4333-8333-333333333333', 200)->>'freeQuestionsRemaining' = '0');
select fixture.assert_true(public.get_credit_state('22222222-2222-4222-8222-222222222222', 200)->>'freeQuestionsRemaining' = '10');
select fixture.assert_true(public.reserve_usage('33333333-3333-4333-8333-333333333333',
  'dddddddd-dddd-4ddd-8ddd-ddddddddddd2', 'question', 3, 200, 2)->>'withinFree' = 'false');
select fixture.assert_true(public.start_usage('33333333-3333-4333-8333-333333333333',
  'dddddddd-dddd-4ddd-8ddd-ddddddddddd2'));
select fixture.assert_true(public.finish_usage('33333333-3333-4333-8333-333333333333',
  'dddddddd-dddd-4ddd-8ddd-ddddddddddd2', 'succeeded', 3)->>'charged' = '3');
select fixture.assert_true(public.get_balance('33333333-3333-4333-8333-333333333333') = 0);
select fixture.assert_true(public.reserve_usage('33333333-3333-4333-8333-333333333333',
  'dddddddd-dddd-4ddd-8ddd-ddddddddddd3', 'question', 3, 200, 2)->>'allowed' = 'false');
select fixture.assert_true((select question_calls_used from public.daily_usage
  where user_id = '33333333-3333-4333-8333-333333333333' and day = (now() at time zone 'UTC')::date) = 10);
reset role;

-- A paid request may settle while ten free holds are active. If one free
-- request then fails, paid work must not consume the returned free slot.
insert into auth.users(id, email) values
  ('44444444-4444-4444-8444-444444444444', 'dave@example.test');
delete from public.welcome_question_grants where user_id = '44444444-4444-4444-8444-444444444444';
insert into public.credit_ledger(user_id, delta, reason) values
  ('44444444-4444-4444-8444-444444444444', 3, 'fixture');
set role service_role;
do $mixed_questions$
declare holds uuid[] := '{}'; op uuid; paid_op uuid; i integer; result jsonb;
begin
  for i in 1..10 loop
    op := gen_random_uuid();
    holds := array_append(holds, op);
    result := public.reserve_usage('44444444-4444-4444-8444-444444444444', op, 'question', 3, 200, 2);
    perform fixture.assert_true(result->>'withinFree' = 'true');
  end loop;
  paid_op := gen_random_uuid();
  result := public.reserve_usage('44444444-4444-4444-8444-444444444444', paid_op, 'question', 3, 200, 2);
  perform fixture.assert_true(result->>'allowed' = 'true' and result->>'withinFree' = 'false');
  perform fixture.assert_true(public.start_usage('44444444-4444-4444-8444-444444444444', paid_op));
  perform fixture.assert_true(public.finish_usage('44444444-4444-4444-8444-444444444444', paid_op, 'succeeded', 3)->>'charged' = '3');
  perform fixture.assert_true(public.finish_usage('44444444-4444-4444-8444-444444444444', paid_op, 'succeeded', 3)->>'charged' = '3');
  perform public.finish_usage('44444444-4444-4444-8444-444444444444', holds[1], 'failed', 0);
  for i in 2..10 loop
    perform fixture.assert_true(public.start_usage('44444444-4444-4444-8444-444444444444', holds[i]));
    perform public.finish_usage('44444444-4444-4444-8444-444444444444', holds[i], 'succeeded', 3);
  end loop;
end;
$mixed_questions$;
select fixture.assert_true(public.get_credit_state('44444444-4444-4444-8444-444444444444', 200)->>'freeQuestionsRemaining' = '1');
select fixture.assert_true((select question_calls_used from public.daily_usage
  where user_id = '44444444-4444-4444-8444-444444444444' and day = (now() at time zone 'UTC')::date) = 9);
select fixture.assert_true(public.get_balance('44444444-4444-4444-8444-444444444444') = 0);
select fixture.assert_true((select count(*) from public.credit_ledger
  where user_id = '44444444-4444-4444-8444-444444444444' and delta = -3) = 1);
reset role;
