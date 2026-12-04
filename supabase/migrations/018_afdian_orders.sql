-- Apply after 017 before enabling the Afdian webhook; core readiness remains 17.
begin;
set local lock_timeout = '3s';
set local statement_timeout = '30s';
do $$ begin
  if public.schema_version() <> 17 then raise exception 'Apply migrations through 017 first'; end if;
end; $$;
create table public.afdian_orders (
  out_trade_no text primary key,
  plan_id text,
  total_amount numeric(18,2),
  remark text,
  status text not null,
  granted_to uuid,
  received_at timestamptz not null default now()
);
alter table public.afdian_orders enable row level security;
revoke all on public.afdian_orders from public, anon, authenticated, service_role;

create function public.record_afdian_order(order_id text, order_plan text, amount text,
  order_remark text, confirmed boolean, redemption_kind text, emails text[], code_hash_hex text,
  daily_limit integer default 200, quantity_review boolean default false) returns jsonb
language plpgsql security definer set search_path = '' as $$
declare previous public.afdian_orders%rowtype; matches uuid[]; recipient uuid; result jsonb;
begin
  if order_id is null or length(order_id) not between 1 and 128 or order_plan is null or
    length(order_plan)>128 or order_remark is null or length(order_remark)>10000 or confirmed is null then
    raise exception 'Invalid order metadata';
  end if;
  insert into public.afdian_orders(out_trade_no,status)
    values (order_id,'unconfirmed')
    on conflict do nothing;
  select * into strict previous from public.afdian_orders o where o.out_trade_no=order_id for update;
  -- Only unconfirmed records may advance. Confirmed outcomes are terminal.
  if previous.status <> 'unconfirmed' then return jsonb_build_object('idempotent',true); end if;
  if not confirmed then return jsonb_build_object('idempotent',false,'status','unconfirmed'); end if;
  update public.afdian_orders o set plan_id=order_plan,
    total_amount=case when amount ~ '^[0-9]{1,12}(\.[0-9]{1,2})?$' then amount::numeric end,
    remark=order_remark,status='confirmed' where o.out_trade_no=order_id;
  if quantity_review then
    update public.afdian_orders o set status='quantity_review' where o.out_trade_no=order_id;
    return jsonb_build_object('status','quantity_review');
  end if;
  if redemption_kind is null or redemption_kind not in ('kits_10','kits_100','pro_month','max_month') then
    update public.afdian_orders o set status='unknown_plan' where o.out_trade_no=order_id;
    return jsonb_build_object('status','unknown_plan');
  end if;
  -- Profile emails are user-editable; the auth email must agree before routing a grant.
  select array_agg(p.id) into matches from public.profiles p join auth.users u on u.id=p.id
    where u.email_confirmed_at is not null and lower(p.email)=lower(u.email) and exists
      (select 1 from unnest(emails) candidate where lower(candidate)=lower(p.email));
  if coalesce(cardinality(matches),0) <> 1 then
    update public.afdian_orders o set status=case when coalesce(cardinality(matches),0)=0 then 'no_user' else 'ambiguous_email' end
      where o.out_trade_no=order_id;
    return jsonb_build_object('status','no_unique_user');
  end if;
  recipient:=matches[1];
  insert into public.redemption_codes(code_hash,kind,created_from)
    values (decode(code_hash_hex,'hex'),redemption_kind,order_id);
  result:=public.redeem_code(recipient,code_hash_hex,daily_limit);
  if result->>'ok'='true' then
    update public.afdian_orders o set status='granted',granted_to=recipient where o.out_trade_no=order_id;
  elsif result->>'code'='REDEEM_NOT_APPLICABLE' then
    delete from public.redemption_codes c where c.code_hash=decode(code_hash_hex,'hex');
    update public.afdian_orders o set status='not_applicable' where o.out_trade_no=order_id;
  else raise exception 'Unexpected order redemption failure';
  end if;
  return jsonb_build_object('idempotent',false,'granted',result->'ok');
end;
$$;
revoke all on function public.record_afdian_order(text,text,text,text,boolean,text,text[],text,integer,boolean)
  from public, anon, authenticated;
grant execute on function public.record_afdian_order(text,text,text,text,boolean,text,text[],text,integer,boolean) to service_role;
insert into public.schema_migrations(version) values (18);
notify pgrst, 'reload schema';
commit;
