-- Disposable PostgreSQL 16 fixture only. Mount migration sources read-only at /migrations.
-- Do not run against an existing database: this creates dummy Supabase roles and users.
\set ON_ERROR_STOP on
set statement_timeout = '10s';
set lock_timeout = '3s';

create role anon nologin;
create role authenticated nologin;
create role service_role nologin bypassrls;
create schema auth;
create table auth.users (
  id uuid primary key,
  email text,
  raw_user_meta_data jsonb not null default '{}'
);
create function auth.uid() returns uuid language sql stable as $$
  select nullif(current_setting('request.jwt.claim.sub', true), '')::uuid;
$$;
grant usage on schema public, auth to anon, authenticated, service_role;
grant execute on function auth.uid() to anon, authenticated, service_role;
-- Simulate Supabase's initial browser grants before migration 007 restricts them.
alter default privileges in schema public grant all on tables to anon, authenticated, service_role;
alter default privileges in schema public grant all on sequences to anon, authenticated, service_role;

\ir /migrations/001_profiles.sql
\ir /migrations/002_user_data.sql
\ir /migrations/003_credits.sql
\ir /migrations/004_journal.sql
\ir /migrations/005_trade_notes.sql
\ir /migrations/006_rename_journal_toggle.sql
\ir /migrations/007_server_rpc_permissions.sql
set statement_timeout = '10s';

create schema test_fixture;
grant usage on schema test_fixture to anon, authenticated, service_role;
create table test_fixture.results(label text not null);
grant insert, select on test_fixture.results to anon, authenticated, service_role;
create function test_fixture.assert_true(ok boolean, label text) returns void
language plpgsql security invoker as $$
begin
  if ok is distinct from true then raise exception 'Assertion failed: %', label; end if;
  insert into test_fixture.results values (label);
end;
$$;
create function test_fixture.assert_denied(query text, label text) returns void
language plpgsql security invoker as $$
begin
  begin
    execute query;
  exception when insufficient_privilege then
    insert into test_fixture.results values (label);
    return;
  end;
  raise exception 'Expected SQLSTATE 42501: %', label;
end;
$$;

insert into auth.users(id, email) values
  ('11111111-1111-4111-8111-111111111111', 'alice@example.test'),
  ('22222222-2222-4222-8222-222222222222', 'bob@example.test');
insert into public.credit_ledger(user_id, delta, reason) values
  ('11111111-1111-4111-8111-111111111111', 100, 'fixture'),
  ('22222222-2222-4222-8222-222222222222', 200, 'fixture');
insert into public.trade_notes(user_id, symbol_base, note_date, direction, outcome, r2_key, body_hash) values
  ('11111111-1111-4111-8111-111111111111', 'NVDA', '2026-10-17', 'long', 'win', 'notes/alice.md', 'alice-hash'),
  ('22222222-2222-4222-8222-222222222222', 'NVDA', '2026-10-17', 'short', 'loss', 'notes/bob.md', 'bob-hash');

select test_fixture.assert_true(count(*) = 6, 'all six RPCs have definer rights and an empty fixed search path')
from pg_proc p join pg_namespace n on n.oid = p.pronamespace
where n.nspname = 'public'
  and p.proname in ('get_balance', 'get_daily_usage', 'increment_deepseek_usage', 'increment_claude_usage', 'get_recent_notes', 'get_symbol_aggregate')
  and p.prosecdef and exists(select 1 from unnest(p.proconfig) c where c in ('search_path=""', 'search_path='));

-- Trusted server role can use every RPC, even with an unrelated caller search path.
set role service_role;
set search_path = pg_catalog;
select test_fixture.assert_true(public.get_balance('11111111-1111-4111-8111-111111111111') = 100, 'service balance Alice');
select test_fixture.assert_true(public.get_balance('22222222-2222-4222-8222-222222222222') = 200, 'service balance Bob');
select public.increment_deepseek_usage('11111111-1111-4111-8111-111111111111', 3);
select public.increment_claude_usage('11111111-1111-4111-8111-111111111111');
select test_fixture.assert_true(count(*) = 1 and min(deepseek_pips_used) = 3 and min(claude_calls_used) = 1, 'service usage increments and lookup')
from public.get_daily_usage('11111111-1111-4111-8111-111111111111');
select test_fixture.assert_true(count(*) = 1 and min(r2_key) = 'notes/alice.md', 'service recent notes scoped to Alice')
from public.get_recent_notes('11111111-1111-4111-8111-111111111111', 'NVDA', 6);
select test_fixture.assert_true(count(*) = 1 and min(r2_key) = 'notes/bob.md', 'service recent notes scoped to Bob')
from public.get_recent_notes('22222222-2222-4222-8222-222222222222', 'NVDA', 6);
select test_fixture.assert_true(count(*) = 1 and min(total) = 1 and min(longs) = 0 and min(shorts) = 1 and min(wins) = 0 and min(losses) = 1, 'service aggregate scoped to Bob')
from public.get_symbol_aggregate('22222222-2222-4222-8222-222222222222', 'NVDA');
-- Service-role direct writes remain available to the API.
insert into public.user_settings(user_id, ai_import_count) values ('22222222-2222-4222-8222-222222222222', 7);
update public.trade_notes set body_hash = 'server-bob-hash' where r2_key = 'notes/bob.md';
select test_fixture.assert_true(count(*) = 1, 'service trade-note mutation remains enabled') from public.trade_notes where body_hash = 'server-bob-hash';
reset role;
reset search_path;

-- Every browser principal is denied all six RPCs, for both own and other-user IDs.
do $$
declare browser text; target uuid; call text;
begin
  foreach browser in array array['anon', 'authenticated'] loop
    execute format('set local role %I', browser);
    perform set_config('request.jwt.claim.sub', '11111111-1111-4111-8111-111111111111', true);
    foreach target in array array['11111111-1111-4111-8111-111111111111'::uuid, '22222222-2222-4222-8222-222222222222'::uuid] loop
      foreach call in array array[
        format('select public.get_balance(%L::uuid)', target),
        format('select * from public.get_daily_usage(%L::uuid)', target),
        format('select public.increment_deepseek_usage(%L::uuid, 99)', target),
        format('select public.increment_claude_usage(%L::uuid)', target),
        format('select * from public.get_recent_notes(%L::uuid, ''NVDA'', 6)', target),
        format('select * from public.get_symbol_aggregate(%L::uuid, ''NVDA'')', target)
      ] loop
        perform test_fixture.assert_denied(call, browser || ' RPC denied for ' || target || ': ' || call);
      end loop;
    end loop;
    execute 'reset role';
  end loop;
end;
$$;

set role authenticated;
set request.jwt.claim.sub = '11111111-1111-4111-8111-111111111111';
insert into public.user_settings(user_id, theme, lang, default_symbol, use_trade_notes)
values ('11111111-1111-4111-8111-111111111111', 'dark', 'zh', 'NVDA', true)
on conflict(user_id) do update set theme = excluded.theme;
insert into public.user_settings(user_id, theme, lang, default_symbol, use_trade_notes)
values ('11111111-1111-4111-8111-111111111111', 'light', 'en', 'AAPL', false)
on conflict(user_id) do update set theme = excluded.theme, lang = excluded.lang, default_symbol = excluded.default_symbol, use_trade_notes = excluded.use_trade_notes;
select test_fixture.assert_true(theme = 'light' and lang = 'en' and default_symbol = 'AAPL' and not use_trade_notes and ai_import_count = 0, 'Alice own settings insert and conflict-update allowed') from public.user_settings;
select test_fixture.assert_denied($q$update public.user_settings set ai_import_count = 99$q$, 'Alice cannot update server-owned import counter');
select test_fixture.assert_denied($q$insert into public.user_settings(user_id, ai_import_count) values ('11111111-1111-4111-8111-111111111111', 99) on conflict(user_id) do update set ai_import_count = excluded.ai_import_count$q$, 'Alice cannot upsert server-owned import counter');
select test_fixture.assert_denied($q$insert into public.user_settings(user_id, theme) values ('22222222-2222-4222-8222-222222222222', 'dark') on conflict(user_id) do update set theme = excluded.theme$q$, 'Alice cannot upsert Bob settings');
select test_fixture.assert_true(count(*) = 0, 'Alice cannot read Bob settings') from public.user_settings where user_id = '22222222-2222-4222-8222-222222222222';
select test_fixture.assert_true(count(*) = 1 and min(r2_key) = 'notes/alice.md', 'Alice reads only own trade note') from public.trade_notes;
select test_fixture.assert_true(count(*) = 0, 'Alice explicit cross-user note read is empty') from public.trade_notes where user_id = '22222222-2222-4222-8222-222222222222';
select test_fixture.assert_denied($q$insert into public.trade_notes(user_id, symbol_base, note_date, r2_key, body_hash) values ('11111111-1111-4111-8111-111111111111', 'AAPL', '2026-10-17', 'notes/browser.md', 'forged')$q$, 'Alice own note insert denied');
select test_fixture.assert_denied($q$update public.trade_notes set body_hash = 'forged' where user_id = '11111111-1111-4111-8111-111111111111'$q$, 'Alice own note update denied');
select test_fixture.assert_denied($q$delete from public.trade_notes where user_id = '11111111-1111-4111-8111-111111111111'$q$, 'Alice own note delete denied');
select test_fixture.assert_denied($q$update public.trade_notes set r2_key = 'forged' where user_id = '22222222-2222-4222-8222-222222222222'$q$, 'Alice cross-user note update denied');
select test_fixture.assert_denied($q$delete from public.user_settings$q$, 'Alice direct settings delete denied');

set request.jwt.claim.sub = '22222222-2222-4222-8222-222222222222';
insert into public.user_settings(user_id, theme) values ('22222222-2222-4222-8222-222222222222', 'dark') on conflict(user_id) do update set theme = excluded.theme;
select test_fixture.assert_true(theme = 'dark' and ai_import_count = 7, 'Bob own settings upsert preserves server counter') from public.user_settings;
select test_fixture.assert_true(count(*) = 1 and min(r2_key) = 'notes/bob.md', 'Bob reads only own trade note') from public.trade_notes;
select test_fixture.assert_true(count(*) = 0, 'Bob explicit cross-user note read is empty') from public.trade_notes where user_id = '11111111-1111-4111-8111-111111111111';
select test_fixture.assert_denied($q$update public.user_settings set ai_import_count = 0$q$, 'Bob cannot reset server-owned import counter');
select test_fixture.assert_denied($q$update public.user_settings set user_id = '11111111-1111-4111-8111-111111111111'$q$, 'Bob cannot change settings ownership');
select test_fixture.assert_denied($q$delete from public.trade_notes$q$, 'Bob direct note mutations denied');
reset role;

set role anon;
set request.jwt.claim.sub = '';
select test_fixture.assert_true(count(*) = 0, 'Anonymous reads no trade notes') from public.trade_notes;
select test_fixture.assert_true(count(*) = 0, 'Anonymous reads no settings') from public.user_settings;
select test_fixture.assert_denied($q$update public.trade_notes set body_hash = 'forged'$q$, 'Anonymous note mutation denied');
select test_fixture.assert_denied($q$insert into public.user_settings(user_id, theme) values ('11111111-1111-4111-8111-111111111111', 'dark')$q$, 'Anonymous settings insert denied');
reset role;

select test_fixture.assert_true(count(*) = 2, 'All source notes survived browser mutation attempts') from public.trade_notes;
select test_fixture.assert_true(sum(ai_import_count) = 7, 'Server-owned counters survived browser attempts') from public.user_settings;
select test_fixture.assert_true(sum(deepseek_pips_used) = 3 and sum(claude_calls_used) = 1, 'Denied RPCs did not mutate usage counters') from public.daily_usage;
select 'PASS: ' || count(*) || ' permission assertions' as result from test_fixture.results;
