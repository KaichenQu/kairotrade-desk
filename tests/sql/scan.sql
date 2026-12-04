-- Disposable PostgreSQL fixture only. Mount migrations read-only at /migrations.
\set ON_ERROR_STOP on
create role anon nologin;
create role authenticated nologin;
create role service_role nologin bypassrls;
grant usage on schema public to anon, authenticated, service_role;
alter default privileges in schema public grant all on tables to anon, authenticated, service_role;
create table public.schema_migrations(version integer primary key);
insert into public.schema_migrations values(20);
create function public.schema_version() returns integer language sql stable as $$ select max(version) from public.schema_migrations $$;
\ir /migrations/021_scan.sql

do $$ begin
  if not (select relrowsecurity from pg_class where oid='public.scan_runs'::regclass)
    or not (select relrowsecurity from pg_class where oid='public.scan_candidates'::regclass) then
    raise exception 'RLS missing';
  end if;
  if has_table_privilege('anon','public.scan_runs','select')
    or has_table_privilege('authenticated','public.scan_candidates','select')
    or has_function_privilege('anon','public.replace_scan_run(jsonb)','execute')
    or has_function_privilege('authenticated','public.replace_scan_run(jsonb)','execute') then
    raise exception 'browser privileges leaked';
  end if;
  if exists(select 1 from pg_policies where tablename in ('scan_runs','scan_candidates')) then
    raise exception 'browser policy unexpectedly created';
  end if;
end $$;

set role service_role;
do $$
declare payload jsonb; run_id uuid;
begin
  payload := '{"run":{"trade_date":"2026-11-11","phase":"final","feed":"delayed_sip","generated_at":"2026-11-11T21:20:04Z","options_flow_enabled":false,"excluded":[],"excluded_counts":{"locked":100},"coverage":{"marketCapLookups":40,"marketCapSkipped":4960},"free_prompt_tokens":100,"free_completion_tokens":20,"free_estimated_cost":0.01,"free_comment_status":"complete","paid_prompt_tokens":0,"paid_completion_tokens":0,"paid_estimated_cost":0,"paid_comment_status":"unconfigured"},"candidates":[{"rank":1,"ticker":"TTEK","name":"Tetra Tech","setup":"A","sources":["momentum"],"price":40.1,"change_pct":5.8,"rvol":3.4,"entry":40.37,"no_chase":41.58,"stop":38.49,"r":1.88,"r_pct":4.66,"target1":44.13,"max_hold_days":5,"flags":["earnings"],"decimals":2,"open":38,"high":40.325,"low":37.08,"vwap":39,"volume":3400000,"avg_volume":1000000,"atr14":1.2535,"sma10":38.5,"sma50":37,"sma200":35,"market_cap":400000000,"previous_close":37.9,"bar_at":"2026-11-11T05:00:00Z","free_quality":"A","free_catalyst":null,"free_risk_flags":[],"free_comment_zh":"等待触发"}]}'::jsonb;
  perform public.replace_scan_run(payload);
  select id into run_id from public.scan_runs;
  if (select entry from public.scan_candidates) <> 40.37 then raise exception 'level changed'; end if;
  if (select free_catalyst from public.scan_candidates) is not null or (select free_quality from public.scan_candidates) <> 'A' then raise exception 'nullable catalyst lost other comment fields';end if;
  if (select (excluded_counts->>'locked')::int from public.scan_runs) <> 100 then raise exception 'excluded counts lost'; end if;
  if (select (coverage->>'marketCapSkipped')::int from public.scan_runs) <> 4960 then raise exception 'coverage lost'; end if;
  payload := jsonb_set(payload,'{candidates,0,entry}','41.00');
  perform public.replace_scan_run(payload);
  if (select count(*) from public.scan_runs) <> 1
    or (select count(*) from public.scan_candidates) <> 1
    or (select entry from public.scan_candidates) <> 41
    or (select free_estimated_cost from public.scan_runs) <> 0.02
    or (select free_prompt_tokens from public.scan_runs) <> 200
    or (select id from public.scan_runs) <> run_id then raise exception 'replacement/cost contract failed'; end if;
  payload := jsonb_set(payload,'{run,generated_at}','"2026-12-01T21:20:04Z"');
  perform public.replace_scan_run(payload);
  begin
    payload := jsonb_set(payload,'{candidates,0,setup}','"invalid"');
    perform public.replace_scan_run(payload);
    raise exception 'invalid candidate accepted';
  exception when check_violation then null;
  end;
  if (select free_estimated_cost from public.scan_runs) <> 0.03
    or (select entry from public.scan_candidates) <> 41 then raise exception 'failed replacement did not roll back'; end if;
  perform public.replace_scan_run(jsonb_set(payload,'{candidates}','[]'));
  if (select count(*) from public.scan_candidates) <> 0 then raise exception 'old candidate retained'; end if;
end $$;
do $$
declare charge_id uuid; other_id uuid;
begin
  charge_id:=public.reserve_scan_comment('2026-11-01','free',19,20);
  if charge_id is null then raise exception 'reservation refused'; end if;
  if public.reserve_scan_comment('2026-11-01','free',2,20) is not null then raise exception 'budget exceeded'; end if;
  if (public.scan_month_cost('2026-11-01')->>'free')::numeric<>19 then raise exception 'reservation not counted';end if;
  perform public.settle_scan_comment(charge_id,100,20,0.01);
  perform public.settle_scan_comment(charge_id,100,20,0.02);
  other_id:=public.reserve_scan_comment('2026-12-01','free',0.5,20);
  if (public.scan_month_cost('2026-11-01')->>'free')::numeric<>0.01
    or (public.scan_month_cost('2026-12-01')->>'free')::numeric<>0.5 then raise exception 'settlement/month separation failed';end if;
  if (select prompt_tokens from public.scan_comment_charges where id=charge_id)<>100 then raise exception 'tokens lost';end if;
end $$;
reset role;
do $$ begin
 if not (select relrowsecurity from pg_class where oid='public.scan_comment_charges'::regclass)
   or has_table_privilege('anon','public.scan_comment_charges','select')
   or has_table_privilege('authenticated','public.scan_comment_charges','insert')
   or has_function_privilege('anon','public.reserve_scan_comment(date,text,numeric,numeric)','execute')
   or has_function_privilege('authenticated','public.settle_scan_comment(uuid,bigint,bigint,numeric)','execute') then raise exception 'charge privileges leaked';end if;
end $$;
select 'scan SQL contracts passed' as result;
