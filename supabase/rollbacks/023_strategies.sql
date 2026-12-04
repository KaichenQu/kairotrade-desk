-- Separate, deliberate operation: deletes imported strategies and signal history.
-- The 022 rollback does not need it.
-- Requires contiguous schema version 23: if 023 was installed without 022, apply
-- 022 first. The rollback intentionally rejects a non-contiguous ledger.
begin;
set local lock_timeout = '3s';
set local statement_timeout = '30s';
do $$ begin
 if public.schema_version() <> 23 then raise exception 'Rollback requires schema version 023'; end if;
end; $$;
drop function public.seed_builtin_strategy(jsonb), public.apply_strategy_run(jsonb);
drop table public.strategy_signals, public.strategies;
delete from public.schema_migrations where version = 23;
notify pgrst, 'reload schema';
commit;
