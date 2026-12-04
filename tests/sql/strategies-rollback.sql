\set ON_ERROR_STOP on
do $$ begin
 if public.schema_version() <> 22 or exists(select 1 from public.schema_migrations where version=23)
   or to_regclass('public.strategies') is not null or to_regclass('public.strategy_signals') is not null
   or to_regprocedure('public.seed_builtin_strategy(jsonb)') is not null
   or to_regprocedure('public.apply_strategy_run(jsonb)') is not null then
  raise exception 'Strategy rollback contract';
 end if;
end $$;
select 'strategy rollback contracts passed' as result;
-- Reinstall 023 with data above 022: check-accounting.sh runs the 022 rollback next, and
-- plan-limits-rollback.sql asserts these rows survive it.
\ir /migrations/023_strategies.sql
insert into public.strategies(id,slug,name,visibility,definition)
 values('5a5a5a5a-5a5a-4a5a-8a5a-5a5a5a5a5a5a','rollback-survivor','Rollback survivor','private','{"version":1}');
insert into public.strategy_signals(strategy_id,symbol,direction,signal_at,status,reference_price)
 values('5a5a5a5a-5a5a-4a5a-8a5a-5a5a5a5a5a5a','SPY','long','2026-01-02T15:30:00Z','pending',500);
