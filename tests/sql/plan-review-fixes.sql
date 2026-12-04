\set ON_ERROR_STOP on
do $$
declare uid uuid:=gen_random_uuid(); other uuid:=gen_random_uuid(); op uuid; second uuid; result jsonb; i integer;
begin
  insert into auth.users(id,email) values (uid,uid||'@example.test'),(other,other||'@example.test');
  insert into public.entitlements(user_id,plan,expires_at) values (uid,'max',now()+interval '30 days');
  for i in 0..1 loop
    op:=gen_random_uuid();perform public.reserve_metered_question(uid,op,100);
    perform fixture.assert_true(public.start_usage(uid,op));
    perform public.finish_metered_question(uid,op,'unknown',0);
    if i=1 then update public.daily_usage set plan_flash_used=0 where user_id=uid; end if;
    result:=public.settle_hold(op,'released','Verified upstream failure');
    perform fixture.assert_true(result->>'charged_units'='0');
    perform fixture.assert_true(public.settle_hold(op,'released','Verified upstream failure')=result);
    perform fixture.assert_true(public.get_credit_state(uid,200)->>'planFlashRemaining'='30');
  end loop;
  op:=gen_random_uuid();second:=gen_random_uuid();
  perform fixture.assert_true(public.reserve_plan_strong(uid,op)=19);
  perform fixture.assert_true(public.reserve_plan_strong(uid,op)=19);
  perform fixture.assert_true(public.reserve_plan_strong(uid,second)=18);
  perform fixture.assert_true(public.reserve_plan_strong(uid,op)=18);
  perform fixture.assert_error(format('select public.reserve_plan_strong(%L,%L)',other,op),'P0001');
  perform public.release_plan_strong(uid,op);
  perform fixture.assert_true(public.reserve_plan_strong(uid,op)=-1);
  perform fixture.assert_true(public.get_credit_state(uid,200)->>'planStrongRemaining'='19');
end;
$$;
\echo PASS plan review: manual Flash refunds, zero floor, audit replay, Strong operation replay and ownership conflicts
