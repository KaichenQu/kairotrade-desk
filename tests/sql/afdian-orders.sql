\set ON_ERROR_STOP on
\ir /migrations/018_afdian_orders.sql
select fixture.assert_true(public.schema_version()=18);
select fixture.assert_true(not has_table_privilege('authenticated','public.afdian_orders','SELECT'));
select fixture.assert_true(not has_function_privilege('authenticated','public.record_afdian_order(text,text,text,text,boolean,text,text[],text,integer,boolean)','EXECUTE'));
do $$
declare uid uuid:=gen_random_uuid(); other uuid:=gen_random_uuid(); victim uuid:=gen_random_uuid(); result jsonb;
  email text:='Afdian+Buyer@example.test'; other_email text:='other-afdian@example.test';
begin
  insert into auth.users(id,email,email_confirmed_at) values (uid,email,now()),(other,other_email,now()),(victim,'victim-afdian@example.test',now());
  result:=public.record_afdian_order('fixture-order','forged','0.01','forged',false,'max_month',array[email],repeat('11',32));
  perform fixture.assert_true((select status='unconfirmed' and granted_to is null and plan_id is null and total_amount is null and remark is null and received_at is not null from public.afdian_orders where out_trade_no='fixture-order'));
  perform fixture.assert_true(not exists(select 1 from public.redemption_codes where created_from='fixture-order'));
  perform public.record_afdian_order('fixture-order','real','10.00',email,true,'kits_10',array[lower(email)],repeat('12',32),50);
  perform fixture.assert_true((select status='granted' and granted_to=uid and total_amount=10 and plan_id='real' and remark=email from public.afdian_orders where out_trade_no='fixture-order'));
  perform fixture.assert_true(public.credit_balance_units(uid)=1000000000);
  result:=public.record_afdian_order('fixture-order','different','100.00',other_email,true,'kits_100',array[other_email],repeat('13',32));
  perform fixture.assert_true(result->>'idempotent'='true');
  perform fixture.assert_true((select count(*)=1 from public.redemption_codes where created_from='fixture-order'));
  perform fixture.assert_true((select reason='redemption' and delta=100 from public.credit_ledger where user_id=uid));
  perform public.record_afdian_order('fixture-unknown','unmapped','10.00',email,true,'',array[email],repeat('14',32));
  perform fixture.assert_true((select status='unknown_plan' from public.afdian_orders where out_trade_no='fixture-unknown'));
  perform public.record_afdian_order('fixture-no-email','real','10.00','thanks',true,'kits_10',array[]::text[],repeat('15',32));
  perform fixture.assert_true((select status='no_user' from public.afdian_orders where out_trade_no='fixture-no-email'));
  perform public.record_afdian_order('fixture-ambiguous','real','10.00','two accounts',true,'kits_10',array[email,other_email],repeat('16',32));
  perform fixture.assert_true((select status='ambiguous_email' from public.afdian_orders where out_trade_no='fixture-ambiguous'));
  update public.profiles set email='victim-afdian@example.test' where id=other;
  update public.profiles set email=null where id=victim;
  perform public.record_afdian_order('fixture-spoof','real','10.00','victim-afdian@example.test',true,'kits_10',array['victim-afdian@example.test'],repeat('17',32));
  perform fixture.assert_true((select status='no_user' and granted_to is null from public.afdian_orders where out_trade_no='fixture-spoof'));
  perform public.record_afdian_order('fixture-pro','pro','30.00',email,true,'pro_month',array[email],repeat('18',32));
  perform fixture.assert_true(public.get_credit_state(uid,200)->>'plan'='pro');
  perform public.record_afdian_order('fixture-max','max','200.00',email,true,'max_month',array[email],repeat('19',32));
  perform fixture.assert_true(public.get_credit_state(uid,200)->>'plan'='max');
  perform public.record_afdian_order('fixture-pro-on-max','pro','30.00',email,true,'pro_month',array[email],repeat('20',32));
  perform fixture.assert_true((select status='not_applicable' and granted_to is null from public.afdian_orders where out_trade_no='fixture-pro-on-max'));
  perform fixture.assert_true(not exists(select 1 from public.redemption_codes where created_from='fixture-pro-on-max'));
  update auth.users set email_confirmed_at=null where id=other;
  update public.profiles set email=other_email where id=other;
  perform public.record_afdian_order('fixture-unverified','real','10.00',other_email,true,'kits_10',array[other_email],repeat('21',32));
  perform fixture.assert_true((select status='no_user' and granted_to is null from public.afdian_orders where out_trade_no='fixture-unverified'));
  perform fixture.assert_true(not exists(select 1 from public.redemption_codes where created_from='fixture-unverified'));
  perform public.record_afdian_order('fixture-quantity','real','90.00',email,true,'pro_month',array[email],repeat('22',32),200,true);
  perform fixture.assert_true((select status='quantity_review' and granted_to is null and total_amount=90 from public.afdian_orders where out_trade_no='fixture-quantity'));
  perform fixture.assert_true(not exists(select 1 from public.redemption_codes where created_from='fixture-quantity'));
  perform fixture.assert_error(format('select public.record_afdian_order(%L,%L,%L,%L,true,%L,array[%L],%L)',
    'fixture-rollback','real','10.00',email,'kits_10',email,'00'),'23514');
  perform fixture.assert_true(not exists(select 1 from public.afdian_orders where out_trade_no='fixture-rollback'));
end;
$$;
\echo PASS Afdian orders: unconfirmed audit, authoritative metadata, case-insensitive grant, replay, mapping/email fallbacks, profile spoof guard, plans and no downgrade
