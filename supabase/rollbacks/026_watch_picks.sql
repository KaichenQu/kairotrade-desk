-- Deletes every stored watch pick. 026 is independent of 022–025, so the guard checks only that 026 is installed
-- and the ledger keeps every other version. Run it before the 025, 024 and 023 rollbacks.
begin;
set local lock_timeout = '3s';
set local statement_timeout = '30s';
do $$ begin
 if not exists(select 1 from public.schema_migrations where version = 26) then raise exception 'Rollback requires migration 026'; end if;
end; $$;
drop table public.watch_picks;
delete from public.schema_migrations where version = 26;
notify pgrst, 'reload schema';
commit;
