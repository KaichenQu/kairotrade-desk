-- Requires a controlled pause of paid routes; never mix legacy writers.
begin;
set local lock_timeout = '3s';
set local statement_timeout = '30s';

-- Old ledger rows store event IDs but no session identity. Never assume a new
-- receipt table can deduplicate historical sessions delivered under new events.
do $guard$
begin
  if exists (select 1 from public.credit_ledger l where l.reason = 'topup') then
    raise exception 'Existing topups require verified event/session reconciliation before migration 008';
  end if;
end;
$guard$;

-- A stable row serializes every balance/quota writer without duplicating money.
create table public.credit_accounts (
  user_id uuid primary key references auth.users(id) on delete cascade
);
create table public.credit_reservations (
  id uuid primary key,
  user_id uuid not null references auth.users(id) on delete cascade,
  kind text not null check (kind in ('fixed', 'note_import')),
  quota_day date not null,
  maximum_pips integer not null check (maximum_pips between 1 and 1000000),
  source text not null check (source in ('free', 'paid', 'import_free')),
  state text not null default 'reserved'
    check (state in ('reserved', 'started', 'review', 'settled', 'released')),
  actual_pips integer check (actual_pips between 0 and maximum_pips),
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now(),
  expires_at timestamptz not null default (now() + interval '15 minutes'),
  check ((kind = 'fixed' and source in ('free', 'paid')) or
         (kind = 'note_import' and source in ('paid', 'import_free'))),
  check ((state in ('settled', 'released')) = (actual_pips is not null))
);
create index credit_reservations_active_user_idx
  on public.credit_reservations(user_id, quota_day)
  where state in ('reserved', 'started', 'review');
create index credit_ledger_user_idx on public.credit_ledger(user_id);
create table public.payment_receipts (
  event_id text primary key check (length(event_id) between 1 and 255),
  session_id text not null unique check (length(session_id) between 1 and 255),
  user_id uuid not null references auth.users(id),
  pack_id text not null,
  amount integer not null check (amount > 0),
  currency text not null,
  pips integer not null check (pips > 0),
  ledger_id uuid not null references public.credit_ledger(id),
  created_at timestamptz not null default now()
);
create index payment_receipts_user_idx on public.payment_receipts(user_id);
alter table public.credit_accounts enable row level security;
alter table public.credit_reservations enable row level security;
alter table public.payment_receipts enable row level security;
revoke all on public.credit_accounts, public.credit_reservations, public.payment_receipts
  from public, anon, authenticated, service_role;

create function public.lock_credit_account(uid uuid) returns void
language plpgsql security definer set search_path = '' as $$
begin
  if uid is null then raise exception 'User required'; end if;
  perform pg_catalog.set_config('lock_timeout', '3000', true);
  insert into public.credit_accounts(user_id) values (uid) on conflict do nothing;
  perform 1 from public.credit_accounts a where a.user_id = uid for update;
  -- Only a never-started request can expire. A late worker must win start_usage
  -- before contacting the model, so it cannot spend an expired reservation.
  update public.credit_reservations r set state = 'released', actual_pips = 0,
    updated_at = clock_timestamp()
    where r.user_id = uid and r.state = 'reserved' and r.expires_at <= clock_timestamp();
end;
$$;
revoke all on function public.lock_credit_account(uuid) from public, anon, authenticated, service_role;

create function public.reserve_usage(uid uuid, operation uuid, usage_kind text,
  maximum integer, daily_limit integer, import_limit integer) returns jsonb
language plpgsql security definer set search_path = '' as $$
declare
  previous public.credit_reservations%rowtype;
  today date;
  balance bigint;
  held bigint;
  free_held bigint;
  used bigint;
  imports bigint;
  import_held bigint;
  allocation text;
begin
  if operation is null or usage_kind is null or usage_kind not in ('fixed', 'note_import')
     or maximum is null or maximum not between 1 and 1000000
     or daily_limit is null or daily_limit not between 0 and 1000000
     or import_limit is null or import_limit not between 0 and 10000 then
    raise exception 'Invalid reservation policy';
  end if;
  perform public.lock_credit_account(uid);
  select * into previous from public.credit_reservations r where r.id = operation;
  if found then
    if previous.user_id <> uid or previous.kind <> usage_kind or previous.maximum_pips <> maximum then
      raise exception 'Operation identifier conflict';
    end if;
    return jsonb_build_object('allowed', previous.state = 'reserved', 'id', operation,
      'withinFree', previous.source <> 'paid', 'maximum', previous.maximum_pips,
      'state', previous.state);
  end if;
  if (select count(*) from public.credit_reservations r where r.user_id = uid
      and r.state in ('reserved', 'started', 'review')) >= 16 then
    return jsonb_build_object('allowed', false, 'code', 'CREDITS_BUSY');
  end if;
  today := (clock_timestamp() at time zone 'America/Los_Angeles')::date;
  select coalesce(sum(l.delta), 0) into balance from public.credit_ledger l where l.user_id = uid;
  select coalesce(sum(r.maximum_pips) filter (where r.source = 'paid'), 0),
         coalesce(sum(r.maximum_pips) filter (where r.source = 'free' and r.quota_day = today), 0),
         count(*) filter (where r.source = 'import_free')
    into held, free_held, import_held from public.credit_reservations r
    where r.user_id = uid and r.state in ('reserved', 'started', 'review');
  select coalesce((select d.deepseek_pips_used from public.daily_usage d
    where d.user_id = uid and d.day = today), 0) into used;
  select coalesce((select u.ai_import_count from public.user_settings u where u.user_id = uid), 0) into imports;
  if balance < 0 or used < 0 or imports < 0 then raise exception 'Existing credit state needs reconciliation'; end if;
  allocation := 'paid';
  if usage_kind = 'fixed' and used + free_held + maximum <= daily_limit then
    allocation := 'free';
  elsif usage_kind = 'note_import' and imports + import_held < import_limit then
    allocation := 'import_free';
  end if;
  if allocation = 'paid' and balance - held < maximum then
    return jsonb_build_object('allowed', false, 'balance', greatest(0, balance - held), 'need', maximum);
  end if;
  insert into public.credit_reservations(id, user_id, kind, quota_day, maximum_pips, source)
    values (operation, uid, usage_kind, today, maximum, allocation);
  return jsonb_build_object('allowed', true, 'id', operation, 'withinFree', allocation <> 'paid',
    'maximum', maximum, 'state', 'reserved');
end;
$$;

create function public.start_usage(uid uuid, operation uuid) returns boolean
language plpgsql security definer set search_path = '' as $$
begin
  perform public.lock_credit_account(uid);
  update public.credit_reservations r set state = 'started', updated_at = clock_timestamp()
    where r.id = operation and r.user_id = uid and r.state = 'reserved';
  return found;
end;
$$;

create function public.finish_usage(uid uuid, operation uuid, outcome text, actual integer) returns jsonb
language plpgsql security definer set search_path = '' as $$
declare
  reservation public.credit_reservations%rowtype;
  debit integer := 0;
begin
  if outcome is null or outcome not in ('succeeded', 'failed', 'unknown') then
    raise exception 'Invalid outcome';
  end if;
  perform public.lock_credit_account(uid);
  select * into reservation from public.credit_reservations r where r.id = operation and r.user_id = uid;
  if not found then raise exception 'Reservation not found'; end if;
  if reservation.state in ('settled', 'released') then
    if (reservation.state = 'settled' and outcome = 'succeeded' and reservation.actual_pips = actual)
       or (reservation.state = 'released' and outcome = 'failed') then
      return jsonb_build_object('settled', true, 'charged', case when reservation.source = 'paid'
        then reservation.actual_pips else 0 end);
    end if;
    raise exception 'Terminal reservation conflict';
  end if;
  if outcome = 'unknown' then
    update public.credit_reservations r set state = 'review', updated_at = clock_timestamp() where r.id = operation;
    return jsonb_build_object('settled', false, 'code', 'ACCOUNTING_PENDING');
  end if;
  if outcome = 'failed' then
    update public.credit_reservations r set state = 'released', actual_pips = 0,
      updated_at = clock_timestamp() where r.id = operation;
    return jsonb_build_object('settled', true, 'charged', 0);
  end if;
  if reservation.state not in ('started', 'review') or actual is null
     or actual not between 1 and reservation.maximum_pips
     or (reservation.kind = 'fixed' and actual <> reservation.maximum_pips) then
    raise exception 'Invalid settlement';
  end if;
  if reservation.source = 'paid' then
    -- All live debits/top-ups use this same guard. Outstanding holds were
    -- already excluded at reservation time; settlement never adds new debt.
    if (select coalesce(sum(l.delta), 0) from public.credit_ledger l where l.user_id = uid) < actual then
      raise exception 'Ledger invariant failed';
    end if;
    debit := actual;
    insert into public.credit_ledger(user_id, delta, reason, ref)
      values (uid, -debit, case when reservation.kind = 'fixed' then 'usage:deepseek' else 'usage:note_import' end, operation::text);
  end if;
  if reservation.kind = 'fixed' then
    insert into public.daily_usage(user_id, day, deepseek_pips_used, claude_calls_used)
      values (uid, reservation.quota_day, actual, 0)
      on conflict (user_id, day) do update set deepseek_pips_used = public.daily_usage.deepseek_pips_used + excluded.deepseek_pips_used;
  elsif reservation.source = 'import_free' then
    insert into public.user_settings(user_id, ai_import_count) values (uid, 1)
      on conflict (user_id) do update set ai_import_count = public.user_settings.ai_import_count + 1;
  end if;
  update public.credit_reservations r set state = 'settled', actual_pips = actual,
    updated_at = clock_timestamp() where r.id = operation;
  return jsonb_build_object('settled', true, 'charged', debit);
end;
$$;

create function public.get_credit_state(uid uuid, daily_limit integer) returns jsonb
language plpgsql security definer set search_path = '' as $$
declare balance bigint; held bigint; free_held bigint; used bigint; today date;
begin
  if daily_limit is null or daily_limit not between 0 and 1000000 then raise exception 'Invalid quota'; end if;
  perform public.lock_credit_account(uid);
  today := (clock_timestamp() at time zone 'America/Los_Angeles')::date;
  select coalesce(sum(l.delta), 0) into balance from public.credit_ledger l where l.user_id = uid;
  select coalesce(sum(r.maximum_pips) filter (where r.source = 'paid'), 0),
    coalesce(sum(r.maximum_pips) filter (where r.source = 'free' and r.quota_day = today), 0)
    into held, free_held from public.credit_reservations r where r.user_id = uid and r.state in ('reserved', 'started', 'review');
  select coalesce((select d.deepseek_pips_used from public.daily_usage d where d.user_id = uid and d.day = today), 0) into used;
  return jsonb_build_object('balance', greatest(0, balance - held), 'freeDeepseekRemaining', greatest(0, daily_limit - used - free_held),
    'reservedBalance', held, 'enabled', true);
end;
$$;

create function public.apply_stripe_payment(uid uuid, event text, session text, pack text,
  amount integer, currency text, pips integer) returns jsonb
language plpgsql security definer set search_path = '' as $$
declare previous public.payment_receipts%rowtype; entry uuid;
begin
  if event is null or length(event) not between 1 and 255 or session is null or length(session) not between 1 and 255
     or currency is distinct from 'cny' or not coalesce((pack = 'pack_300' and amount = 3000 and pips = 300)
       or (pack = 'pack_1100' and amount = 10000 and pips = 1100)
       or (pack = 'pack_3500' and amount = 30000 and pips = 3500), false) then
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

-- Retain old read contracts, but qualify every reference under an empty path.
create or replace function public.get_balance(uid uuid) returns integer
language sql stable security definer set search_path = '' as $$
  select coalesce(sum(l.delta), 0)::integer from public.credit_ledger l where l.user_id = uid;
$$;
create or replace function public.get_daily_usage(uid uuid)
returns table(deepseek_pips_used integer, claude_calls_used integer)
language sql stable security definer set search_path = '' as $$
  select d.deepseek_pips_used, d.claude_calls_used from public.daily_usage d
    where d.user_id = uid and d.day = (now() at time zone 'America/Los_Angeles')::date;
$$;
create or replace function public.increment_deepseek_usage(uid uuid, pips integer) returns void
language plpgsql security definer set search_path = '' as $$
begin
  perform public.lock_credit_account(uid);
  insert into public.daily_usage(user_id, day, deepseek_pips_used, claude_calls_used)
    values (uid, (now() at time zone 'America/Los_Angeles')::date, pips, 0)
    on conflict (user_id, day) do update set deepseek_pips_used = public.daily_usage.deepseek_pips_used + excluded.deepseek_pips_used;
end;
$$;
create or replace function public.increment_claude_usage(uid uuid) returns void
language plpgsql security definer set search_path = '' as $$
begin
  perform public.lock_credit_account(uid);
  insert into public.daily_usage(user_id, day, deepseek_pips_used, claude_calls_used)
    values (uid, (now() at time zone 'America/Los_Angeles')::date, 0, 1)
    on conflict (user_id, day) do update set claude_calls_used = public.daily_usage.claude_calls_used + 1;
end;
$$;
create or replace function public.get_recent_notes(uid uuid, sym text, lim integer default 6)
returns setof public.trade_notes language sql stable security definer set search_path = '' as $$
  select n.* from public.trade_notes n where n.user_id = uid and n.symbol_base = sym
    order by n.note_date desc, n.created_at desc limit lim;
$$;
create or replace function public.get_symbol_aggregate(uid uuid, sym text)
returns table(total integer, longs integer, shorts integer, wins integer, losses integer)
language sql stable security definer set search_path = '' as $$
  select count(*)::integer, count(*) filter (where n.direction = 'long')::integer,
    count(*) filter (where n.direction = 'short')::integer, count(*) filter (where n.outcome = 'win')::integer,
    count(*) filter (where n.outcome = 'loss')::integer from public.trade_notes n where n.user_id = uid and n.symbol_base = sym;
$$;
-- Legacy writers cannot safely participate in the new reservation protocol.
revoke execute on function public.increment_deepseek_usage(uuid, integer), public.increment_claude_usage(uuid) from service_role;
revoke insert, update, delete, truncate, references, trigger on public.credit_ledger, public.daily_usage
  from public, anon, authenticated, service_role;
revoke all on function public.reserve_usage(uuid, uuid, text, integer, integer, integer),
  public.start_usage(uuid, uuid), public.finish_usage(uuid, uuid, text, integer),
  public.get_credit_state(uuid, integer), public.apply_stripe_payment(uuid, text, text, text, integer, text, integer)
  from public, anon, authenticated;
grant execute on function public.reserve_usage(uuid, uuid, text, integer, integer, integer),
  public.start_usage(uuid, uuid), public.finish_usage(uuid, uuid, text, integer),
  public.get_credit_state(uuid, integer), public.apply_stripe_payment(uuid, text, text, text, integer, text, integer)
  to service_role;
commit;
