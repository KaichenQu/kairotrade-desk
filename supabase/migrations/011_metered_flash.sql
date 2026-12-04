-- Cutover: pause all credit-backed routes, settle/reconcile every active hold,
-- apply this migration, then deploy the metered application. Old application
-- versions fail closed for question and paid fixed usage after the cutover.
-- Rollback requires another coordinated migration and cannot simply redeploy
-- old binaries after unit debits exist.
begin;
set local lock_timeout = '3s';
set local statement_timeout = '30s';

do $guard$
begin
  if exists (select 1 from public.credit_reservations where state in ('reserved', 'started', 'review')) then
    raise exception 'Active credit reservations require reconciliation before metered cutover';
  end if;
end;
$guard$;

create table public.credit_unit_ledger (
  id uuid primary key default gen_random_uuid(),
  user_id uuid not null references auth.users(id) on delete cascade,
  delta_units bigint not null check (delta_units < 0),
  reservation_id uuid not null unique references public.credit_reservations(id),
  created_at timestamptz not null default now()
);
create index credit_unit_ledger_user_idx on public.credit_unit_ledger(user_id);
alter table public.credit_unit_ledger enable row level security;
revoke all on public.credit_unit_ledger from public, anon, authenticated, service_role;

alter table public.credit_reservations add column maximum_units bigint;
alter table public.credit_reservations add column actual_units bigint;
alter table public.credit_reservations
  add constraint credit_reservations_metered_units_check check
    ((kind = 'metered_question' and maximum_units between 1 and 1000000000000
      and ((state in ('settled', 'released')) = (actual_units is not null))
      and (actual_units is null or actual_units between 0 and maximum_units))
      or (kind <> 'metered_question' and maximum_units is null and actual_units is null)) not valid;
alter table public.credit_reservations drop constraint credit_reservations_kind_check;
alter table public.credit_reservations drop constraint credit_reservations_kind_source_check;
alter table public.credit_reservations add constraint credit_reservations_kind_check
  check (kind in ('fixed', 'question', 'metered_question', 'note_import')) not valid;
alter table public.credit_reservations add constraint credit_reservations_kind_source_check
  check ((kind = 'fixed' and source in ('free', 'paid')) or
         (kind in ('question', 'metered_question') and source in ('question_free', 'welcome_question', 'paid')) or
         (kind = 'note_import' and source in ('paid', 'import_free'))) not valid;

-- Existing grants, receipts and ledger rows are never converted or rewritten.
-- One pip remains 0.1 CNY; one unit is 0.00000001 CNY.
create function public.credit_balance_units(uid uuid) returns bigint
language sql stable security definer set search_path = '' as $$
  select coalesce((select sum(l.delta) from public.credit_ledger l where l.user_id = uid), 0) * 10000000
       + coalesce((select sum(l.delta_units) from public.credit_unit_ledger l where l.user_id = uid), 0);
$$;
revoke all on function public.credit_balance_units(uuid) from public, anon, authenticated, service_role;

create function public.reserve_metered_question(uid uuid, operation uuid, maximum_units bigint) returns jsonb
language plpgsql security definer set search_path = '' as $$
declare
  previous public.credit_reservations%rowtype;
  today date := (clock_timestamp() at time zone 'UTC')::date;
  question_used integer;
  question_held bigint;
  welcome_used integer;
  welcome_held bigint;
  held_units bigint;
  available bigint;
  allocation text := 'paid';
begin
  if operation is null or maximum_units is null or maximum_units not between 1 and 1000000000000 then
    raise exception 'Invalid metered reservation';
  end if;
  perform public.lock_credit_account(uid);
  select * into previous from public.credit_reservations r where r.id = operation;
  if found then
    if previous.user_id <> uid or previous.kind <> 'metered_question' or previous.maximum_units <> maximum_units then
      raise exception 'Operation identifier conflict';
    end if;
    return jsonb_build_object('allowed', previous.state = 'reserved', 'id', operation,
      'withinFree', previous.source <> 'paid', 'maximum', previous.maximum_units,
      'state', previous.state, 'unitVersion', 1);
  end if;
  if (select count(*) from public.credit_reservations r where r.user_id = uid
      and r.state in ('reserved', 'started', 'review')) >= 16 then
    return jsonb_build_object('allowed', false, 'code', 'CREDITS_BUSY', 'unitVersion', 1);
  end if;
  select coalesce((select d.question_calls_used from public.daily_usage d
    where d.user_id = uid and d.day = today), 0) into question_used;
  select count(*) into question_held from public.credit_reservations r
    where r.user_id = uid and r.source = 'question_free' and r.quota_day = today
      and r.state in ('reserved', 'started', 'review');
  select g.questions_used into welcome_used from public.welcome_question_grants g where g.user_id = uid;
  select count(*) into welcome_held from public.credit_reservations r
    where r.user_id = uid and r.source = 'welcome_question' and r.state in ('reserved', 'started', 'review');
  if question_used + question_held < 10 then
    allocation := 'question_free';
  elsif welcome_used is not null and welcome_used + welcome_held < 100 then
    allocation := 'welcome_question';
  end if;
  if allocation = 'paid' then
    select coalesce(sum(case when r.kind = 'metered_question' then r.maximum_units
      else r.maximum_pips::bigint * 10000000 end), 0) into held_units
      from public.credit_reservations r where r.user_id = uid and r.source = 'paid'
        and r.state in ('reserved', 'started', 'review');
    available := public.credit_balance_units(uid) - held_units;
    if available < 0 then raise exception 'Existing credit state needs reconciliation'; end if;
    if available < maximum_units then
      return jsonb_build_object('allowed', false, 'balanceUnits', available,
        'needUnits', maximum_units, 'unitVersion', 1);
    end if;
  end if;
  insert into public.credit_reservations(id, user_id, kind, quota_day, maximum_pips,
    maximum_units, source) values (operation, uid, 'metered_question', today, 1, maximum_units, allocation);
  return jsonb_build_object('allowed', true, 'id', operation, 'withinFree', allocation <> 'paid',
    'maximum', maximum_units, 'state', 'reserved', 'unitVersion', 1);
end;
$$;

create function public.finish_metered_question(uid uuid, operation uuid, outcome text, charged_units bigint) returns jsonb
language plpgsql security definer set search_path = '' as $$
declare reservation public.credit_reservations%rowtype; debit bigint := 0;
begin
  if outcome is null or outcome not in ('succeeded', 'failed', 'unknown') then raise exception 'Invalid outcome'; end if;
  perform public.lock_credit_account(uid);
  select * into reservation from public.credit_reservations r where r.id = operation and r.user_id = uid;
  if not found or reservation.kind <> 'metered_question' then raise exception 'Metered reservation not found'; end if;
  if reservation.state in ('settled', 'released') then
    if (reservation.state = 'settled' and outcome = 'succeeded' and reservation.actual_units = charged_units)
       or (reservation.state = 'released' and outcome = 'failed') then
      return jsonb_build_object('settled', true, 'chargedUnits', case when reservation.source = 'paid'
        then reservation.actual_units else 0 end, 'unitVersion', 1);
    end if;
    raise exception 'Terminal reservation conflict';
  end if;
  if outcome = 'unknown' then
    update public.credit_reservations r set state = 'review', updated_at = clock_timestamp() where r.id = operation;
    return jsonb_build_object('settled', false, 'code', 'ACCOUNTING_PENDING', 'unitVersion', 1);
  end if;
  if outcome = 'failed' then
    update public.credit_reservations r set state = 'released', actual_pips = 0, actual_units = 0,
      updated_at = clock_timestamp() where r.id = operation;
    return jsonb_build_object('settled', true, 'chargedUnits', 0, 'unitVersion', 1);
  end if;
  if reservation.state not in ('started', 'review') or charged_units is null
     or charged_units not between 1 and reservation.maximum_units then raise exception 'Invalid metered settlement'; end if;
  if reservation.source = 'paid' then
    if public.credit_balance_units(uid) < charged_units then raise exception 'Ledger invariant failed'; end if;
    debit := charged_units;
    insert into public.credit_unit_ledger(user_id, delta_units, reservation_id)
      values (uid, -debit, operation);
  elsif reservation.source = 'question_free' then
    insert into public.daily_usage(user_id, day, deepseek_pips_used, claude_calls_used, question_calls_used)
      values (uid, reservation.quota_day, 0, 0, 1)
      on conflict (user_id, day) do update
        set question_calls_used = public.daily_usage.question_calls_used + 1;
  elsif reservation.source = 'welcome_question' then
    update public.welcome_question_grants g set questions_used = g.questions_used + 1
      where g.user_id = uid and g.questions_used < 100;
    if not found then raise exception 'Welcome question grant invariant failed'; end if;
  end if;
  update public.credit_reservations r set state = 'settled', actual_pips = 0, actual_units = charged_units,
    updated_at = clock_timestamp() where r.id = operation;
  return jsonb_build_object('settled', true, 'chargedUnits', debit, 'unitVersion', 1);
end;
$$;

revoke all on function public.reserve_metered_question(uuid, uuid, bigint),
  public.finish_metered_question(uuid, uuid, text, bigint) from public, anon, authenticated, service_role;
commit;

set lock_timeout = '3s';
set statement_timeout = '30s';
alter table public.credit_reservations validate constraint credit_reservations_metered_units_check;
alter table public.credit_reservations validate constraint credit_reservations_kind_check;
alter table public.credit_reservations validate constraint credit_reservations_kind_source_check;
reset lock_timeout;
reset statement_timeout;

-- Replace legacy RPCs in one transaction so every writer sees the same unit balance.
begin;
set local lock_timeout = '3s';
set local statement_timeout = '30s';

create or replace function public.lock_credit_account(uid uuid) returns void
language plpgsql security definer set search_path = '' as $$
begin
  if uid is null then raise exception 'User required'; end if;
  perform pg_catalog.set_config('lock_timeout', '3000', true);
  insert into public.credit_accounts(user_id) values (uid) on conflict do nothing;
  perform 1 from public.credit_accounts a where a.user_id = uid for update;
  -- Only a never-started request can expire. A late worker must win start_usage
  -- before contacting the model, so it cannot spend an expired reservation.
  update public.credit_reservations r set state = 'released', actual_pips = 0,
    actual_units = case when r.kind = 'metered_question' then 0 else null end,
    updated_at = clock_timestamp()
    where r.user_id = uid and r.state = 'reserved' and r.expires_at <= clock_timestamp();
end;
$$;

create or replace function public.reserve_usage(uid uuid, operation uuid, usage_kind text,
  maximum integer, daily_limit integer, import_limit integer) returns jsonb
language plpgsql security definer set search_path = '' as $$
declare
  previous public.credit_reservations%rowtype;
  today date;
  balance_units bigint;
  held_units bigint;
  free_held bigint;
  used bigint;
  imports bigint;
  import_held bigint;
  question_held bigint;
  welcome_held bigint;
  welcome_used integer;
  allocation text;
begin
  if operation is null or usage_kind is null or usage_kind not in ('fixed', 'question', 'note_import')
     or maximum is null or maximum not between 1 and 1000000
     or daily_limit is null or daily_limit not between 0 and 1000000
     or import_limit is null or import_limit not between 0 and 10000 then
    raise exception 'Invalid reservation policy';
  end if;
  if usage_kind = 'question' then raise exception 'Legacy question billing is disabled'; end if;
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
  today := case when usage_kind = 'question' then (clock_timestamp() at time zone 'UTC')::date
    else (clock_timestamp() at time zone 'America/Los_Angeles')::date end;
  select public.credit_balance_units(uid) into balance_units;
  select coalesce(sum(case when r.kind = 'metered_question' then r.maximum_units else r.maximum_pips::bigint * 10000000 end) filter (where r.source = 'paid'), 0),
         coalesce(sum(r.maximum_pips) filter (where r.source = 'free' and r.quota_day = today), 0),
         count(*) filter (where r.source = 'import_free'),
         count(*) filter (where r.source = 'question_free' and r.quota_day = today),
         count(*) filter (where r.source = 'welcome_question')
    into held_units, free_held, import_held, question_held, welcome_held from public.credit_reservations r
    where r.user_id = uid and r.state in ('reserved', 'started', 'review');
  select coalesce((select case when usage_kind = 'question' then d.question_calls_used
    else d.deepseek_pips_used end from public.daily_usage d
    where d.user_id = uid and d.day = today), 0) into used;
  select coalesce((select u.ai_import_count from public.user_settings u where u.user_id = uid), 0) into imports;
  select g.questions_used into welcome_used from public.welcome_question_grants g where g.user_id = uid;
  if balance_units < 0 or used < 0 or imports < 0 then raise exception 'Existing credit state needs reconciliation'; end if;
  allocation := 'paid';
  if usage_kind = 'question' and used + question_held < 10 then
    allocation := 'question_free';
  elsif usage_kind = 'question' and welcome_used is not null and welcome_used + welcome_held < 100 then
    allocation := 'welcome_question';
  elsif usage_kind = 'fixed' and used + free_held + maximum <= daily_limit then
    allocation := 'free';
  elsif usage_kind = 'note_import' and imports + import_held < import_limit then
    allocation := 'import_free';
  end if;
  if allocation = 'paid' and usage_kind = 'fixed' then
    raise exception 'Legacy fixed paid billing is disabled';
  end if;
  if allocation = 'paid' and balance_units - held_units < maximum::bigint * 10000000 then
    return jsonb_build_object('allowed', false, 'balance', greatest(0, balance_units - held_units)::numeric / 10000000, 'need', maximum);
  end if;
  insert into public.credit_reservations(id, user_id, kind, quota_day, maximum_pips, source)
    values (operation, uid, usage_kind, today, maximum, allocation);
  return jsonb_build_object('allowed', true, 'id', operation, 'withinFree', allocation <> 'paid',
    'maximum', maximum, 'state', 'reserved');
end;
$$;


create or replace function public.finish_usage(uid uuid, operation uuid, outcome text, actual integer) returns jsonb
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
  if reservation.kind = 'metered_question' then raise exception 'Metered settlement requires unit RPC'; end if;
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
     or (reservation.kind in ('fixed', 'question') and actual <> reservation.maximum_pips) then
    raise exception 'Invalid settlement';
  end if;
  if reservation.source = 'paid' then
    if public.credit_balance_units(uid) < actual::bigint * 10000000 then
      raise exception 'Ledger invariant failed';
    end if;
    debit := actual;
    insert into public.credit_ledger(user_id, delta, reason, ref)
      values (uid, -debit, case when reservation.kind in ('fixed', 'question') then 'usage:deepseek' else 'usage:note_import' end, operation::text);
  end if;
  if reservation.kind = 'fixed' then
    insert into public.daily_usage(user_id, day, deepseek_pips_used, claude_calls_used)
      values (uid, reservation.quota_day, actual, 0)
      on conflict (user_id, day) do update set deepseek_pips_used = public.daily_usage.deepseek_pips_used + excluded.deepseek_pips_used;
  elsif reservation.kind = 'question' and reservation.source = 'question_free' then
    insert into public.daily_usage(user_id, day, deepseek_pips_used, claude_calls_used, question_calls_used)
      values (uid, reservation.quota_day, 0, 0, 1)
      on conflict (user_id, day) do update
        set question_calls_used = public.daily_usage.question_calls_used + 1;
  elsif reservation.kind = 'question' and reservation.source = 'welcome_question' then
    update public.welcome_question_grants g set questions_used = g.questions_used + 1
      where g.user_id = uid and g.questions_used < 100;
    if not found then raise exception 'Welcome question grant invariant failed'; end if;
  elsif reservation.source = 'import_free' then
    insert into public.user_settings(user_id, ai_import_count) values (uid, 1)
      on conflict (user_id) do update set ai_import_count = public.user_settings.ai_import_count + 1;
  end if;
  update public.credit_reservations r set state = 'settled', actual_pips = actual,
    updated_at = clock_timestamp() where r.id = operation;
  return jsonb_build_object('settled', true, 'charged', debit);
end;
$$;


create or replace function public.get_credit_state(uid uuid, daily_limit integer) returns jsonb
language plpgsql security definer set search_path = '' as $$
declare balance_units bigint; held_units bigint; free_held bigint; used bigint; today date;
  questions_used bigint; questions_held bigint; utc_today date;
  welcome_used integer; welcome_held bigint;
begin
  if daily_limit is null or daily_limit not between 0 and 1000000 then raise exception 'Invalid quota'; end if;
  perform public.lock_credit_account(uid);
  today := (clock_timestamp() at time zone 'America/Los_Angeles')::date;
  select public.credit_balance_units(uid) into balance_units;
  select coalesce(sum(case when r.kind = 'metered_question' then r.maximum_units else r.maximum_pips::bigint * 10000000 end) filter (where r.source = 'paid'), 0),
    coalesce(sum(r.maximum_pips) filter (where r.source = 'free' and r.quota_day = today), 0),
    count(*) filter (where r.source = 'welcome_question')
    into held_units, free_held, welcome_held from public.credit_reservations r
    where r.user_id = uid and r.state in ('reserved', 'started', 'review');
  select coalesce((select d.deepseek_pips_used from public.daily_usage d where d.user_id = uid and d.day = today), 0) into used;
  utc_today := (clock_timestamp() at time zone 'UTC')::date;
  select coalesce((select d.question_calls_used from public.daily_usage d
    where d.user_id = uid and d.day = utc_today), 0) into questions_used;
  select count(*) into questions_held from public.credit_reservations r
    where r.user_id = uid and r.quota_day = utc_today and r.source = 'question_free'
      and r.state in ('reserved', 'started', 'review');
  select g.questions_used into welcome_used from public.welcome_question_grants g where g.user_id = uid;
  return jsonb_build_object('freeQuestionsRemaining', greatest(0, 10 - questions_used - questions_held),
    'dailyFreeQuestionsLimit', 10, 'welcomeQuestionsRemaining', greatest(0, 100 - coalesce(welcome_used, 100) - welcome_held),
    'welcomeQuestionsLimit', case when welcome_used is null then 0 else 100 end,
    'balance', greatest(0, balance_units - held_units)::numeric / 10000000,
    'balanceUnits', greatest(0, balance_units - held_units), 'reservedUnits', held_units,
    'unitVersion', 1, 'currency', 'CNY', 'unitsPerYuan', 100000000, 'freeDeepseekRemaining', greatest(0, daily_limit - used - free_held),
    'reservedBalance', held_units::numeric / 10000000, 'enabled', true);
end;
$$;

grant execute on function public.reserve_metered_question(uuid, uuid, bigint),
  public.finish_metered_question(uuid, uuid, text, bigint) to service_role;
commit;
