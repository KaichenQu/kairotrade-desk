-- Runs from the disposable 023 fixture; never targets a deployed database.
\set ON_ERROR_STOP on
insert into public.schema_migrations select generate_series(1,22) on conflict do nothing;
create function public.schema_version() returns integer
language sql stable security definer set search_path = '' as $$
 select coalesce(min(v.version)-1,0) from generate_series(1,
  (select coalesce(max(version),0)+1 from public.schema_migrations)) v(version)
 where not exists(select 1 from public.schema_migrations m where m.version=v.version);
$$;
revoke all on function public.schema_version() from public, anon, authenticated;
grant execute on function public.schema_version() to service_role;
create temporary table previous_strategy_rpc as
 select pg_get_functiondef('public.apply_strategy_run(jsonb)'::regprocedure) as definition,
 pg_get_functiondef('public.schema_version()'::regprocedure) as readiness;
set role service_role;
insert into public.strategies(id,slug,name,visibility,definition)
 values('74747474-7474-4474-8474-747474747474','replay-fixture','Replay fixture','private','{}');
-- A new API payload also works before 024: 023 ignores unknown JSON fields.
select public.apply_strategy_run('[{"strategy_id":"74747474-7474-4474-8474-747474747474","last_run_at":"2026-11-11T20:17:00Z","last_bar_at":"2026-11-11T20:00:00Z","delete_pending":[],"signals":[{"strategy_id":"74747474-7474-4474-8474-747474747474","symbol":"SPY","direction":"long","signal_at":"2026-11-11T18:30:00Z","status":"open","reference_price":100,"entry_at":"2026-11-11T18:30:00Z","entry_price":100,"stop_price":98,"target_price":104,"replay_through":"2026-11-11T20:00:00Z"}]}]');
reset role;
\ir /migrations/024_strategy_replay_through.sql

do $$ begin
 if public.schema_version()<>24 then raise exception '024 ledger'; end if;
 if (select readiness from previous_strategy_rpc)<>pg_get_functiondef('public.schema_version()'::regprocedure) then raise exception '024 changed core readiness'; end if;
 if (select replay_through from public.strategy_signals where symbol='SPY') is not null then raise exception '024 invented historical progress'; end if;
 if has_column_privilege('anon','public.strategy_signals','replay_through','select')
  or has_column_privilege('authenticated','public.strategy_signals','replay_through','update')
  or has_function_privilege('anon','public.apply_strategy_run(jsonb)','execute')
  or has_function_privilege('authenticated','public.apply_strategy_run(jsonb)','execute') then raise exception '024 browser privileges'; end if;
 if not has_column_privilege('service_role','public.strategy_signals','replay_through','update')
  or not has_function_privilege('service_role','public.apply_strategy_run(jsonb)','execute') then raise exception '024 service privileges'; end if;
end $$;
set role service_role;
do $$
declare sid uuid:='74747474-7474-4474-8474-747474747474'; run jsonb; later jsonb; changed jsonb;
begin
 -- The released API's old shape remains writable after the additive migration.
 run:=jsonb_build_object('strategy_id',sid,'last_run_at','2026-11-11T21:17:00Z','last_bar_at','2026-11-11T21:00:00Z',
  'delete_pending','[]'::jsonb,'signals',jsonb_build_array(jsonb_build_object('strategy_id',sid,'symbol','SPY','direction','long',
  'signal_at','2026-11-11T18:30:00Z','status','open','reference_price',100,'entry_at','2026-11-11T18:30:00Z','entry_price',100,'stop_price',98,'target_price',104)));
 perform public.apply_strategy_run(jsonb_build_array(run));
 if not exists(select 1 from public.strategy_signals where strategy_id=sid and status='open' and replay_through is null) then raise exception 'old shape rejected'; end if;
 -- A boundary-only update must persist with an otherwise unchanged signal.
 run:=jsonb_set(run,'{signals,0,replay_through}','"2026-11-11T21:00:00Z"');
 perform public.apply_strategy_run(jsonb_build_array(run));
 if (select replay_through from public.strategy_signals where strategy_id=sid)<>'2026-11-11T21:00:00Z'::timestamptz then raise exception 'new boundary missing'; end if;
 later:=jsonb_set(run,'{last_run_at}','"2026-11-11T21:27:00Z"');
 later:=jsonb_set(later,'{signals,0,replay_through}','"2026-11-11T20:30:00Z"');
 perform public.apply_strategy_run(jsonb_build_array(later));
 if (select replay_through from public.strategy_signals where strategy_id=sid)<>'2026-11-11T21:00:00Z'::timestamptz then raise exception 'boundary regressed'; end if;
 later:=jsonb_set(later,'{signals,0,replay_through}','"2026-11-11T21:30:00Z"');
 later:=jsonb_set(later,'{signals,0,stop_price}','97');
 perform public.apply_strategy_run(jsonb_build_array(later));
 if not exists(select 1 from public.strategy_signals where strategy_id=sid and replay_through='2026-11-11T21:30:00Z'::timestamptz and stop_price=97) then raise exception 'boundary and bracket not saved together'; end if;
 -- An old call cannot erase newer progress.
 perform public.apply_strategy_run(jsonb_build_array(later #- '{signals,0,replay_through}'));
 if (select replay_through from public.strategy_signals where strategy_id=sid)<>'2026-11-11T21:30:00Z'::timestamptz then raise exception 'old shape erased progress'; end if;
 -- An invalid later item rolls back both the bracket and its boundary.
 changed:=jsonb_set(later,'{signals,0,replay_through}','"2026-11-11T22:00:00Z"');
 run:=jsonb_set(changed,'{signals,0,direction}','"invalid"');
 begin
  perform public.apply_strategy_run(jsonb_build_array(changed,run));
  raise exception 'invalid row accepted';
 exception when check_violation then null;
 end;
 if (select replay_through from public.strategy_signals where strategy_id=sid)<>'2026-11-11T21:30:00Z'::timestamptz then raise exception 'partial boundary transaction'; end if;
end $$;
reset role;
\ir /rollbacks/024_strategy_replay_through.sql

do $$ begin
 if (select definition from previous_strategy_rpc)<>pg_get_functiondef('public.apply_strategy_run(jsonb)'::regprocedure) then raise exception '024 rollback RPC drift'; end if;
 if public.schema_version()<>23 or exists(select 1 from information_schema.columns where table_schema='public' and table_name='strategy_signals' and column_name='replay_through') then raise exception '024 rollback schema'; end if;
 if not exists(select 1 from public.strategy_signals where strategy_id='74747474-7474-4474-8474-747474747474' and status='open' and stop_price=97) then raise exception '024 rollback discarded signal'; end if;
 if has_function_privilege('anon','public.apply_strategy_run(jsonb)','execute') or not has_function_privilege('service_role','public.apply_strategy_run(jsonb)','execute') then raise exception '024 rollback grants'; end if;
end $$;
set role service_role;
-- New optional fields remain harmless against the restored 023 RPC as well.
select public.apply_strategy_run('[{"strategy_id":"74747474-7474-4474-8474-747474747474","last_run_at":"2026-11-11T22:17:00Z","last_bar_at":"2026-11-11T22:00:00Z","delete_pending":[],"signals":[{"strategy_id":"74747474-7474-4474-8474-747474747474","symbol":"SPY","direction":"long","signal_at":"2026-11-11T18:30:00Z","status":"open","reference_price":100,"entry_at":"2026-11-11T18:30:00Z","entry_price":100,"stop_price":97,"target_price":104,"replay_through":"2026-11-11T22:00:00Z"}]}]');
reset role;
select 'strategy replay-through SQL contracts passed' as result;
