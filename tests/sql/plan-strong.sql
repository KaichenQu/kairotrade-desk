\set ON_ERROR_STOP on
select fixture.assert_true(not has_function_privilege('authenticated','public.reserve_plan_strong(uuid,uuid)','EXECUTE'));
select fixture.assert_true(not has_function_privilege('authenticated','public.release_plan_strong(uuid,uuid)','EXECUTE'));
do $$
declare uid uuid:=gen_random_uuid(); op uuid; i integer;
begin
  insert into auth.users(id,email) values (uid,uid||'@example.test');
  perform fixture.assert_true(public.reserve_plan_strong(uid)=-1);
  insert into public.entitlements(user_id,plan,expires_at) values (uid,'pro',now()+interval '30 days');
  perform fixture.assert_true(public.reserve_plan_strong(uid)=-1);
  update public.entitlements set plan='max' where user_id=uid;
  for i in 1..20 loop
    op:=gen_random_uuid();perform fixture.assert_true(public.reserve_plan_strong(uid,op)=20-i);
  end loop;
  perform fixture.assert_true(public.reserve_plan_strong(uid)=-1);
  perform fixture.assert_true(public.get_credit_state(uid,200)->>'planStrongRemaining'='0');
  perform fixture.assert_true(public.credit_balance_units(uid)=0);
  -- Refunds retain the reservation's UTC date across midnight and are idempotent.
  update public.daily_usage set day=(clock_timestamp() at time zone 'UTC')::date-1 where user_id=uid;
  update public.credit_reservations set quota_day=(clock_timestamp() at time zone 'UTC')::date-1 where user_id=uid;
  perform fixture.assert_true(public.get_credit_state(uid,200)->>'planStrongRemaining'='20');
  perform public.release_plan_strong(uid,op);perform public.release_plan_strong(uid,op);
  perform fixture.assert_true((select plan_strong_used=19 from public.daily_usage where user_id=uid));
  perform fixture.assert_true(public.reserve_plan_strong(uid)=19);
  update public.entitlements set expires_at=now()-interval '1 day' where user_id=uid;
  perform fixture.assert_true(public.reserve_plan_strong(uid)=-1);
end;
$$;
\echo PASS Strong quota: free/pro/expired denial, 21st call denied, UTC reset, original-day idempotent refunds, zero unit charge
