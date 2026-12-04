-- Disposable PostgreSQL fixture only; mount migrations and rollbacks read-only at /migrations and /rollbacks.
-- check-accounting.sh then runs the rollback once more and expects its guard to refuse.
\set ON_ERROR_STOP on
do $$ begin
 if not exists(select 1 from pg_roles where rolname='anon') then create role anon nologin; end if;
 if not exists(select 1 from pg_roles where rolname='authenticated') then create role authenticated nologin; end if;
 if not exists(select 1 from pg_roles where rolname='service_role') then create role service_role nologin bypassrls; end if;
end $$;
grant usage on schema public to anon, authenticated, service_role;
-- Supabase's default grants, which the migration must revoke for browsers.
alter default privileges in schema public grant all on tables to anon, authenticated, service_role;
create table public.schema_migrations(version integer primary key);
-- 022–025 held back: 026 depends only on 021, and its rollback must still run.
insert into public.schema_migrations values (21);
\ir /migrations/026_watch_picks.sql

do $$ begin
  if not (select relrowsecurity from pg_class where oid = 'public.watch_picks'::regclass) then raise exception 'RLS contract'; end if;
  if has_table_privilege('anon', 'public.watch_picks', 'select,insert,update,delete')
    or has_table_privilege('authenticated', 'public.watch_picks', 'select,insert,update,delete')
    or has_table_privilege('service_role', 'public.watch_picks', 'update,delete')
    or not has_table_privilege('service_role', 'public.watch_picks', 'select,insert') then raise exception 'table privileges'; end if;
end $$;

set role service_role;
insert into public.watch_picks(pick_date, picks) values ('2026-11-23', '[]'), ('2026-11-24', '[{"symbol":"AAPL","close":231.25},{"symbol":"MSFT","close":420.5}]');
-- The API's rerun: on_conflict=pick_date with ignore-duplicates.
insert into public.watch_picks(pick_date, picks) values ('2026-11-24', '[{"symbol":"NVDA","close":180}]') on conflict (pick_date) do nothing;
do $$
declare bad text;
begin
  begin insert into public.watch_picks(pick_date) values ('2026-11-24'); raise exception 'primary key missing'; exception when unique_violation then null; end;
  foreach bad in array array['{"symbol":"AAPL"}', '[1,2,3]', '"AAPL"'] loop
    begin insert into public.watch_picks(pick_date, picks) values ('2026-11-20', bad::jsonb); raise exception 'picks check missing for %', bad; exception when check_violation then null; end;
  end loop;
  if (select count(*) from public.watch_picks) <> 2
    or (select picks->0->>'symbol' from public.watch_picks where pick_date = '2026-11-24') <> 'AAPL'
    or (select picks from public.watch_picks where pick_date = '2026-11-23') <> '[]'::jsonb then raise exception 'service rows'; end if;
end $$;
reset role;

set role anon;
do $$ begin
  begin perform 1 from public.watch_picks; raise exception 'anon read'; exception when insufficient_privilege then null; end;
  begin insert into public.watch_picks(pick_date) values ('2026-11-19'); raise exception 'anon write'; exception when insufficient_privilege then null; end;
end $$;
reset role;
set role authenticated;
do $$ begin
  begin perform 1 from public.watch_picks; raise exception 'authenticated read'; exception when insufficient_privilege then null; end;
  begin insert into public.watch_picks(pick_date) values ('2026-11-19'); raise exception 'authenticated insert'; exception when insufficient_privilege then null; end;
  begin update public.watch_picks set picks = '[]'; raise exception 'authenticated update'; exception when insufficient_privilege then null; end;
  begin delete from public.watch_picks; raise exception 'authenticated delete'; exception when insufficient_privilege then null; end;
end $$;
reset role;

\ir /rollbacks/026_watch_picks.sql
do $$ begin
  if to_regclass('public.watch_picks') is not null
    or exists(select 1 from public.schema_migrations where version = 26)
    or not exists(select 1 from public.schema_migrations where version = 21) then raise exception 'rollback contract'; end if;
end $$;
select 'watch picks contracts passed' as result;
