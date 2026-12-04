-- Disposable PostgreSQL fixture only; mount migrations and rollbacks read-only at /migrations and /rollbacks.
-- check-accounting.sh then runs the rollback once more and expects its guard to refuse.
\set ON_ERROR_STOP on
do $$ begin
 if not exists(select 1 from pg_roles where rolname='anon') then create role anon nologin; end if;
 if not exists(select 1 from pg_roles where rolname='authenticated') then create role authenticated nologin; end if;
 if not exists(select 1 from pg_roles where rolname='service_role') then create role service_role nologin bypassrls; end if;
end $$;
create schema auth;
create table auth.users(id uuid primary key);
create function auth.uid() returns uuid language sql stable as $$ select nullif(current_setting('request.jwt.claim.sub', true), '')::uuid $$;
grant usage on schema auth to anon, authenticated, service_role;
grant execute on function auth.uid() to anon, authenticated, service_role;
grant usage on schema public to anon, authenticated, service_role;
alter default privileges in schema public grant all on tables to anon, authenticated, service_role;
create table public.schema_migrations(version integer primary key);
insert into public.schema_migrations values (21);
insert into auth.users values ('00000000-0000-0000-0000-00000000000a');

\ir /migrations/025_watch_positions.sql
set role authenticated;
set request.jwt.claim.sub = '00000000-0000-0000-0000-00000000000a';
insert into public.watch_positions(symbol) values ('NVDA');
reset role;
\ir /migrations/027_drop_watch_positions.sql
do $$ begin
  if to_regclass('public.watch_positions') is not null or to_regprocedure('public.watch_positions_limit()') is not null
    or not exists(select 1 from public.schema_migrations where version = 25)
    or not exists(select 1 from public.schema_migrations where version = 27) then raise exception 'drop contract'; end if;
end $$;

\ir /rollbacks/027_drop_watch_positions.sql
do $$ begin
  if to_regclass('public.watch_positions') is null or to_regprocedure('public.watch_positions_limit()') is null
    or not (select relrowsecurity from pg_class where oid = 'public.watch_positions'::regclass)
    or has_table_privilege('anon', 'public.watch_positions', 'select')
    or has_table_privilege('authenticated', 'public.watch_positions', 'update')
    or not has_table_privilege('authenticated', 'public.watch_positions', 'select,insert,delete')
    or exists(select 1 from public.schema_migrations where version = 27)
    or not exists(select 1 from public.schema_migrations where version = 25)
    or (select count(*) from public.watch_positions) <> 0 then raise exception 'rollback contract'; end if;
end $$;
set role authenticated;
set request.jwt.claim.sub = '00000000-0000-0000-0000-00000000000a';
insert into public.watch_positions(symbol) select 'T' || n from generate_series(1, 30) n;
do $$ begin
  begin insert into public.watch_positions(symbol) values ('T31'); raise exception 'limit missing'; exception when sqlstate 'KT030' then null; end;
end $$;
reset role;
select 'watch positions drop contracts passed' as result;
