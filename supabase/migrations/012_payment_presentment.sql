-- Preserve Stripe's customer currency alongside the original integration amount.
-- Credit application and receipt metadata share one transaction and session guard.
begin;
set local lock_timeout = '3s';
set local statement_timeout = '30s';
alter table public.payment_receipts
  add column presentment_amount bigint,
  add column presentment_currency text;
alter table public.payment_receipts
  add constraint payment_receipts_presentment_valid check (
    (presentment_amount is null and presentment_currency is null) or
    (presentment_amount is not null and presentment_currency is not null
      and presentment_amount between 1 and 9007199254740991 and presentment_currency ~ '^[a-z]{3}$')
  ) not valid;
commit;

set lock_timeout = '3s';
set statement_timeout = '30s';
alter table public.payment_receipts validate constraint payment_receipts_presentment_valid;
reset lock_timeout;
reset statement_timeout;

begin;
set local lock_timeout = '3s';
set local statement_timeout = '30s';
create function public.apply_stripe_payment_with_presentment(uid uuid, event text, session text,
  pack text, amount integer, currency text, pips integer,
  presentment_amount bigint, presentment_currency text) returns jsonb
language plpgsql security definer set search_path = '' as $$
declare
  result jsonb;
  previous public.payment_receipts%rowtype;
  received_amount bigint := presentment_amount;
  received_currency text := presentment_currency;
begin
  if received_amount is null or received_amount not between 1 and 9007199254740991 or
     received_currency is null or received_currency !~ '^[a-z]{3}$' then
    raise exception 'Invalid presentment details';
  end if;
  result := public.apply_stripe_payment(uid, event, session, pack, amount, currency, pips);
  select * into strict previous from public.payment_receipts p where p.session_id = $3;
  if previous.presentment_amount is not null and
     (previous.presentment_amount <> received_amount or previous.presentment_currency <> received_currency) then
    raise exception 'Presentment receipt conflict';
  end if;
  update public.payment_receipts p set presentment_amount = received_amount,
    presentment_currency = received_currency where p.session_id = $3;
  return result;
end;
$$;
revoke all on function public.apply_stripe_payment_with_presentment(uuid,text,text,text,integer,text,integer,bigint,text)
  from public, anon, authenticated;
grant execute on function public.apply_stripe_payment_with_presentment(uuid,text,text,text,integer,text,integer,bigint,text)
  to service_role;
commit;
