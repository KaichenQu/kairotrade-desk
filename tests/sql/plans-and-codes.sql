\set ON_ERROR_STOP on
\ir /migrations/017_plans_and_codes.sql
select fixture.assert_true(public.schema_version() = 17);
select fixture.assert_true(not has_table_privilege('authenticated','public.redemption_codes','SELECT'));
select fixture.assert_true(not has_table_privilege('authenticated','public.entitlements','INSERT'));
select fixture.assert_true(not has_function_privilege('authenticated','public.redeem_code(uuid,text,integer)','EXECUTE'));
select fixture.assert_true(has_function_privilege('service_role','public.redeem_code(uuid,text,integer)','EXECUTE'));
do $$
declare uid uuid := gen_random_uuid(); code bytea; result jsonb; op uuid; expiry timestamptz; i integer;
begin
  insert into auth.users(id,email) values (uid,uid||'@example.test');
  perform fixture.assert_true(public.redeem_code(uid,repeat('00',32))->>'code'='REDEEM_INVALID');
  for i in 1..2 loop
    code := decode(repeat(case when i=1 then '01' else '02' end,32),'hex');
    insert into public.redemption_codes(code_hash,kind,created_from) values (code,case when i=1 then 'kits_10' else 'kits_100' end,'fixture');
    result := public.redeem_code(uid,encode(code,'hex'),50);
    perform fixture.assert_true(result->'credits'->>'freeDeepseekRemaining'='50');
    perform fixture.assert_true(result->>'ok'='true');
    perform fixture.assert_true((result->>'kitsAdded')::int=case when i=1 then 1000 else 10000 end);
    perform fixture.assert_true(public.redeem_code(uid,encode(code,'hex'))->>'code'='REDEEM_USED');
  end loop;
  perform fixture.assert_true(public.credit_balance_units(uid)=11000000000);
  perform fixture.assert_true((select count(*) from public.credit_ledger where user_id=uid and reason='redemption')=2);
  code:=decode(repeat('03',32),'hex');
  insert into public.redemption_codes(code_hash,kind,created_from) values (code,'pro_month','fixture');
  perform fixture.assert_true(public.redeem_code(uid,encode(code,'hex'))->>'plan'='pro');
  select expires_at into expiry from public.entitlements where user_id=uid;
  code:=decode(repeat('04',32),'hex');
  insert into public.redemption_codes(code_hash,kind,created_from) values (code,'pro_month','fixture');
  perform public.redeem_code(uid,encode(code,'hex'));
  perform fixture.assert_true((select expires_at=expiry+interval '30 days' from public.entitlements where user_id=uid));
  for i in 1..30 loop
    op:=gen_random_uuid();
    perform fixture.assert_true(public.reserve_metered_question(uid,op,100)->>'withinFree'='true');
    perform fixture.assert_true((select source='plan_flash' from public.credit_reservations where id=op));
    perform public.start_usage(uid,op);
    perform fixture.assert_true(public.finish_metered_question(uid,op,'succeeded',10)->>'chargedUnits'='0');
  end loop;
  perform fixture.assert_true(public.get_credit_state(uid,200)->>'planFlashRemaining'='0');
  -- The 31st request falls through daily, welcome and wallet in that order.
  for i in 1..3 loop
    if i=2 then
      update public.daily_usage set question_calls_used=5 where user_id=uid;
    elsif i=3 then delete from public.welcome_question_grants where user_id=uid; end if;
    op:=gen_random_uuid(); perform public.reserve_metered_question(uid,op,100);
    perform fixture.assert_true((select source=case i when 1 then 'question_free' when 2 then 'welcome_question' else 'paid' end
      from public.credit_reservations where id=op));
    perform public.finish_metered_question(uid,op,'failed',0);
  end loop;
  -- Prior UTC day counters cannot consume today's allowance.
  update public.daily_usage set day=(clock_timestamp() at time zone 'UTC')::date-1 where user_id=uid;
  perform fixture.assert_true(public.get_credit_state(uid,200)->>'planFlashRemaining'='30');
  op:=gen_random_uuid(); perform public.reserve_metered_question(uid,op,100);
  perform fixture.assert_true(public.get_credit_state(uid,200)->>'planFlashRemaining'='29');
  perform public.finish_metered_question(uid,op,'failed',0);
  perform public.finish_metered_question(uid,op,'failed',0);
  perform fixture.assert_true(public.get_credit_state(uid,200)->>'planFlashRemaining'='30');
  op:=gen_random_uuid(); perform public.reserve_metered_question(uid,op,100);
  update public.credit_reservations set expires_at=now()-interval '1 second' where id=op;
  perform fixture.assert_true(public.get_credit_state(uid,200)->>'planFlashRemaining'='30');
  select expires_at into expiry from public.entitlements where user_id=uid;
  code:=decode(repeat('05',32),'hex');
  insert into public.redemption_codes(code_hash,kind,created_from) values (code,'max_month','fixture');
  perform fixture.assert_true(public.redeem_code(uid,encode(code,'hex'))->>'plan'='max');
  perform fixture.assert_true((select expires_at=expiry from public.entitlements where user_id=uid));
  op:=gen_random_uuid(); perform fixture.assert_true(public.reserve_plan_strong(uid,op)=19);
  perform public.release_plan_strong(uid,op); perform public.release_plan_strong(uid,op);
  perform fixture.assert_true(public.get_credit_state(uid,200)->>'planStrongRemaining'='20');
  code:=decode(repeat('06',32),'hex');
  insert into public.redemption_codes(code_hash,kind,created_from) values (code,'pro_month','fixture');
  perform fixture.assert_true(public.redeem_code(uid,encode(code,'hex'))->>'code'='REDEEM_NOT_APPLICABLE');
  perform fixture.assert_true((select redeemed_at is null from public.redemption_codes where code_hash=code));
  update public.entitlements set expires_at=now()-interval '1 day' where user_id=uid;
  perform fixture.assert_true(public.get_credit_state(uid,200)->>'plan'='free');
  perform fixture.assert_true(public.redeem_code(uid,encode(code,'hex'))->>'plan'='pro');
end;
$$;
\echo PASS plans and codes: ledger, replay, expiry, renewal, upgrade, downgrade guard, 31st Flash, UTC reset, failure and expiration refunds
