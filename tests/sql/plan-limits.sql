\set ON_ERROR_STOP on
-- Run after 022 in the disposable accounting database.
select fixture.assert_true((select convalidated from pg_catalog.pg_constraint
 where conrelid='public.daily_usage'::regclass and conname='daily_usage_plan_flash_used_check'));
select fixture.assert_true(not has_function_privilege('authenticated','public.reserve_metered_question(uuid,uuid,bigint)','EXECUTE'));
select fixture.assert_true(has_function_privilege('service_role','public.get_credit_state(uuid,integer)','EXECUTE'));
do $$
declare uid uuid; op uuid; i integer; tier text; allowance integer; state jsonb;
begin
 foreach tier in array array['free','pro','max'] loop
  uid:=gen_random_uuid();
  insert into auth.users(id,email) values(uid,uid||'@example.test');
  if tier<>'free' then
   insert into public.entitlements(user_id,plan,expires_at) values(uid,tier,now()+interval '30 days');
  end if;
  allowance:=case tier when 'free' then 10 when 'pro' then 100 else 200 end;
  state:=public.get_credit_state(uid,200);
  perform fixture.assert_true((state->>'dailyFreeQuestionsLimit')::int=10);
  perform fixture.assert_true((state->>'planFlashLimit')::int=case tier when 'free' then 0 else allowance end);
  for i in 1..allowance loop
   op:=gen_random_uuid();perform public.reserve_metered_question(uid,op,100);
   perform fixture.assert_true((select source=case tier when 'free' then 'question_free' else 'plan_flash' end from public.credit_reservations where id=op));
   perform public.start_usage(uid,op);
   perform public.finish_metered_question(uid,op,'succeeded',10);
  end loop;
  state:=public.get_credit_state(uid,200);
  perform fixture.assert_true((state->>case tier when 'free' then 'freeQuestionsRemaining' else 'planFlashRemaining' end)::int=0);
  -- Past the plan backstop, preserve the existing free/welcome/Kits fall-through.
  op:=gen_random_uuid();perform public.reserve_metered_question(uid,op,100);
  perform fixture.assert_true((select source<>case tier when 'free' then 'question_free' else 'plan_flash' end from public.credit_reservations where id=op));
  perform public.finish_metered_question(uid,op,'failed',0);
  if tier='max' then
   for i in 1..20 loop perform fixture.assert_true(public.reserve_plan_strong(uid)=20-i);end loop;
   perform fixture.assert_true(public.reserve_plan_strong(uid)=-1);
  end if;
 end loop;
end;
$$;
\echo PASS Basic 10 / Pro 100 / Max 200, metered fallback, unchanged advanced 20, service-only grants
