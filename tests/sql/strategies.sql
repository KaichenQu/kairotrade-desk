-- Disposable PostgreSQL fixture only; mount migrations read-only at /migrations.
\set ON_ERROR_STOP on
do $$ begin
 if not exists(select 1 from pg_roles where rolname='anon') then create role anon nologin; end if;
 if not exists(select 1 from pg_roles where rolname='authenticated') then create role authenticated nologin; end if;
 if not exists(select 1 from pg_roles where rolname='service_role') then create role service_role nologin bypassrls; end if;
end $$;
grant usage on schema public to anon, authenticated, service_role;
alter default privileges in schema public grant all on tables to anon, authenticated, service_role;
create table public.schema_migrations(version integer primary key);
insert into public.schema_migrations values(21);
\ir /migrations/023_strategies.sql

do $$ begin
  if exists(select 1 from pg_class where oid in ('public.strategies'::regclass,'public.strategy_signals'::regclass) and not relrowsecurity)
    or exists(select 1 from pg_policies where tablename in ('strategies','strategy_signals')) then raise exception 'RLS contract'; end if;
  if has_table_privilege('anon','public.strategies','select')
    or has_table_privilege('authenticated','public.strategy_signals','insert')
    or has_function_privilege('anon','public.seed_builtin_strategy(jsonb)','execute')
    or has_function_privilege('authenticated','public.apply_strategy_run(jsonb)','execute') then raise exception 'browser privileges'; end if;
  if not has_table_privilege('service_role','public.strategies','update')
    or not has_table_privilege('service_role','public.strategy_signals','delete') then raise exception 'service privileges'; end if;
end $$;
set role service_role;
do $$
declare sid uuid; signal_id uuid; run jsonb; payload jsonb; snapshot jsonb; changed jsonb; before_count bigint;
begin
  perform public.seed_builtin_strategy('{"name":"Core v2","version":1}');
  select id into sid from public.strategies;
  update public.strategies set visibility='private';
  perform public.seed_builtin_strategy('{"name":"Core refreshed","version":2}');
  if (select count(*) from public.strategies)<>1 or (select visibility from public.strategies)<>'private'
    or (select name from public.strategies)<>'Core refreshed' or (select id from public.strategies)<>sid then raise exception 'seed refresh';end if;
  run:=jsonb_build_object('strategy_id',sid,'last_run_at','2026-11-11T20:17:00Z','last_bar_at','2026-11-11T20:00:00Z',
    'delete_pending','[]'::jsonb,'signals',jsonb_build_array(jsonb_build_object('strategy_id',sid,'symbol','SPY','direction','long',
    'signal_at','2026-11-11T18:30:00Z','status','pending','reference_price',100,'stop_price',98,'target_price',104)));
  payload:=jsonb_build_array(run);
  perform public.apply_strategy_run(payload);
  select id,to_jsonb(strategy_signals) into signal_id,snapshot from public.strategy_signals;
  perform public.apply_strategy_run(payload);
  if (select to_jsonb(strategy_signals) from public.strategy_signals)<>snapshot then raise exception 'idempotence';end if;
  run:=jsonb_set(run,'{signals,0,status}','"open"');
  run:=jsonb_set(run,'{signals,0,entry_at}','"2026-11-11T18:30:00Z"');
  run:=jsonb_set(run,'{signals,0,entry_price}','101');
  run:=jsonb_set(run,'{signals,0,stop_price}','99');
  run:=jsonb_set(run,'{signals,0,target_price}','105');
  perform public.apply_strategy_run(jsonb_build_array(run));
  if (select entry_price from public.strategy_signals)<>101 or (select status from public.strategy_signals)<>'open'
    or (select stop_price from public.strategy_signals)<>99 then raise exception 'pending fill';end if;
  run:=jsonb_set(run,'{signals,0,entry_price}','888');
  run:=jsonb_set(run,'{signals,0,entry_at}','"2026-11-11T19:00:00Z"');
  run:=jsonb_set(run,'{signals,0,stop_price}','97');
  run:=jsonb_set(run,'{signals,0,target_price}','109');
  perform public.apply_strategy_run(jsonb_build_array(run));
  if (select entry_price from public.strategy_signals)<>101 or (select entry_at from public.strategy_signals)<>'2026-11-11T18:30:00Z'::timestamptz
    or (select stop_price from public.strategy_signals)<>97 or (select target_price from public.strategy_signals)<>109 then raise exception 'immutable entry/relock';end if;
  -- A regressed pending observation cannot replace an open row or delete it.
  perform public.apply_strategy_run(payload);
  changed:=jsonb_set(run,'{delete_pending}',jsonb_build_array(signal_id));
  changed:=jsonb_set(changed,'{signals}','[]');
  perform public.apply_strategy_run(jsonb_build_array(changed));
  if (select status from public.strategy_signals)<>'open' then raise exception 'open regression';end if;
  run:=jsonb_set(run,'{signals,0,status}','"target"');
  run:=jsonb_set(run,'{signals,0,exit_at}','"2026-11-11T20:00:00Z"');
  run:=jsonb_set(run,'{signals,0,exit_price}','109');
  perform public.apply_strategy_run(jsonb_build_array(run));
  select to_jsonb(strategy_signals) into snapshot from public.strategy_signals;
  perform public.apply_strategy_run(payload);
  run:=jsonb_set(run,'{signals,0,status}','"unresolved"');
  perform public.apply_strategy_run(jsonb_build_array(run));
  if (select to_jsonb(strategy_signals) from public.strategy_signals)<>snapshot then raise exception 'final rewrite';end if;
  -- Pending cancellation and unresolved rows have no invented exit price.
  payload:=jsonb_set(payload,'{0,signals,0,symbol}','"QQQ"');
  perform public.apply_strategy_run(payload);
  select id into signal_id from public.strategy_signals where symbol='QQQ';
  changed:=jsonb_set(changed,'{delete_pending}',jsonb_build_array(signal_id));
  perform public.apply_strategy_run(jsonb_build_array(changed));
  if exists(select 1 from public.strategy_signals where symbol='QQQ') then raise exception 'pending delete';end if;
  run:=jsonb_set(run,'{signals,0,symbol}','"IWM"');
  run:=jsonb_set(run,'{signals,0,status}','"open"');
  run:=jsonb_set(run,'{signals,0,exit_at}','null');
  run:=jsonb_set(run,'{signals,0,exit_price}','null');
  perform public.apply_strategy_run(jsonb_build_array(run));
  run:=jsonb_set(run,'{signals,0,status}','"unresolved"');
  run:=jsonb_set(run,'{signals,0,exit_at}','null');
  run:=jsonb_set(run,'{signals,0,exit_price}','null');
  perform public.apply_strategy_run(jsonb_build_array(run));
  if not exists(select 1 from public.strategy_signals where symbol='IWM' and status='unresolved' and exit_price is null) then raise exception 'unresolved';end if;
  -- A later invalid row rolls back the entire run, including its earlier inserts.
  before_count:=(select count(*) from public.strategy_signals);
  payload:=jsonb_set(payload,'{0,signals,0,symbol}','"DIA"');
  changed:=jsonb_set(payload->0,'{signals,0,direction}','"invalid"');
  begin
    perform public.apply_strategy_run(payload || jsonb_build_array(changed));
    raise exception 'invalid direction accepted';
  exception when check_violation then null;
  end;
  if (select count(*) from public.strategy_signals)<>before_count then raise exception 'partial transaction';end if;
  begin
    insert into public.strategies(slug,name,visibility,definition) values ('BAD','Bad','public','{}');
    raise exception 'invalid slug accepted';
  exception when check_violation then null;
  end;
  delete from public.strategies where id=sid;
  if exists(select 1 from public.strategy_signals) then raise exception 'cascade';end if;
  insert into public.strategies(slug,name,owner_user_id,visibility,status,definition)
   values('c41-core-v2','User definition','11111111-1111-1111-1111-111111111111','private','draft','{}');
  if not public.seed_builtin_strategy('{"name":"Should not replace"}') then raise exception 'seed did not report collision';end if;
  if not exists(select 1 from public.strategies where name='User definition' and status='draft' and owner_user_id is not null and visibility='private' and definition='{}') then raise exception 'user slug taken over';end if;
end $$;
reset role;
select 'strategy SQL contracts passed' as result;

\ir /fixtures/strategy-replay-through.sql
