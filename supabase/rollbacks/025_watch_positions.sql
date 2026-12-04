-- Deletes every user's watch positions. 025 is independent of 022–024, so the guard checks only that 025 is
-- installed and the ledger keeps every other version. Run it before the 024 and 023 rollbacks: with 022–024
-- present, schema_version() reads 25 until this one is gone.
begin;
set local lock_timeout = '3s';
set local statement_timeout = '30s';
do $$ begin
 if not exists(select 1 from public.schema_migrations where version = 25) then raise exception 'Rollback requires migration 025'; end if;
 -- 027 dropped the table; its rollback recreates it.
 if exists(select 1 from public.schema_migrations where version = 27) then raise exception 'Roll back 027 first'; end if;
end; $$;
drop trigger watch_positions_limit on public.watch_positions;
drop table public.watch_positions;
drop function public.watch_positions_limit();
delete from public.schema_migrations where version = 25;
notify pgrst, 'reload schema';
commit;
