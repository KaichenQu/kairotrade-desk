-- Extend the existing service-only atomic payment contract with whole-CNY top-ups.
-- Existing pack entitlements and replay guards remain valid. No rows are rewritten.
begin;
set local lock_timeout = '3s';
set local statement_timeout = '30s';

create or replace function public.apply_stripe_payment(uid uuid, event text, session text, pack text,
  amount integer, currency text, pips integer) returns jsonb
language plpgsql security definer set search_path = '' as $$
declare previous public.payment_receipts%rowtype; entry uuid;
begin
  if event is null or length(event) not between 1 and 255 or session is null or length(session) not between 1 and 255
     or currency is distinct from 'cny' or not coalesce((pack = 'pack_300' and amount = 3000 and pips = 300)
       or (pack = 'pack_1100' and amount = 10000 and pips = 1100)
       or (pack = 'pack_3500' and amount = 30000 and pips = 3500)
       or (amount between 500 and 99999900 and amount % 100 = 0
         and pack = 'wallet_cny_' || amount::text and pips = amount / 10), false) then
    raise exception 'Invalid payment';
  end if;
  perform public.lock_credit_account(uid);
  if exists (select 1 from public.payment_receipts r where r.event_id = event and r.session_id <> session) then
    raise exception 'Payment replay conflict';
  end if;
  select * into previous from public.payment_receipts r where r.event_id = event or r.session_id = session limit 1;
  if found then
    if previous.user_id <> uid or previous.session_id <> session or previous.pack_id <> pack
       or previous.amount <> amount or previous.currency <> currency or previous.pips <> pips then
      raise exception 'Payment replay conflict';
    end if;
    return jsonb_build_object('idempotent', true);
  end if;
  insert into public.credit_ledger(user_id, delta, reason, ref) values (uid, pips, 'topup', event) returning id into entry;
  insert into public.payment_receipts(event_id, session_id, user_id, pack_id, amount, currency, pips, ledger_id)
    values (event, session, uid, pack, amount, currency, pips, entry);
  return jsonb_build_object('idempotent', false);
end;
$$;

revoke all on function public.apply_stripe_payment(uuid,text,text,text,integer,text,integer)
  from public, anon, authenticated;
grant execute on function public.apply_stripe_payment(uuid,text,text,text,integer,text,integer)
  to service_role;
notify pgrst, 'reload schema';
commit;
