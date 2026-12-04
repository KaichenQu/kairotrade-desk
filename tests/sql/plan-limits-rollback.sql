\set ON_ERROR_STOP on
-- Run after the real 022 rollback, before reapplying 022 and the new allowance fixture.
select fixture.assert_true(public.schema_version()=21);
-- 023 stays installed with its rows: rolling back 022 never drops strategies or signals.
select fixture.assert_true(exists(select 1 from public.schema_migrations where version=23));
select fixture.assert_true(exists(select 1 from public.strategies where slug='rollback-survivor'));
select fixture.assert_true(exists(select 1 from public.strategy_signals s join public.strategies t on t.id=s.strategy_id
 where t.slug='rollback-survivor' and s.symbol='SPY'));
select fixture.assert_true((select convalidated from pg_catalog.pg_constraint
 where conrelid='public.daily_usage'::regclass and conname='daily_usage_plan_flash_used_check'));
select fixture.assert_true(not has_function_privilege('authenticated','public.reserve_metered_question(uuid,uuid,bigint)','EXECUTE'));
select fixture.assert_true(has_function_privilege('service_role','public.get_credit_state(uuid,integer)','EXECUTE'));
do $$
declare uid uuid; tier text; state jsonb; op uuid; i integer;
begin
 foreach tier in array array['free','pro','max'] loop
  uid:=gen_random_uuid();
  insert into auth.users(id,email) values(uid,uid||'@rollback.fixture.invalid');
  if tier<>'free' then
   insert into public.entitlements(user_id,plan,expires_at) values(uid,tier,now()+interval '30 days');
  end if;
  state:=public.get_credit_state(uid,200);
  perform fixture.assert_true((state->>'dailyFreeQuestionsLimit')::int=5);
  perform fixture.assert_true((state->>'planFlashLimit')::int=case tier when 'free' then 0 else 30 end);
  if tier<>'free' then
   for i in 1..30 loop
    op:=gen_random_uuid();perform public.reserve_metered_question(uid,op,100);
    perform fixture.assert_true((select source='plan_flash' from public.credit_reservations where id=op));
    perform public.start_usage(uid,op);
    perform public.finish_metered_question(uid,op,'succeeded',10);
   end loop;
   op:=gen_random_uuid();perform public.reserve_metered_question(uid,op,100);
   perform fixture.assert_true((select source<>'plan_flash' from public.credit_reservations where id=op));
   perform public.finish_metered_question(uid,op,'failed',0);
  end if;
 end loop;
end;
$$;
\echo PASS 022 rollback keeps 023 strategies and signals, restores Basic 5 / Pro 30 / Max 30, legacy fallback, validated constraint and service-only grants
