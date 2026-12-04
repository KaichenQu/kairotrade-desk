-- Daily plan quotas here must match planFlashDaily/planStrongDaily in internal/accounts/credits.go.
-- Migrate first, then deploy. Rollback: retain new data and restore 016/011 RPC bodies.
begin;
set local lock_timeout = '3s';
set local statement_timeout = '30s';
do $$ begin
  if public.schema_version() <> 16 then raise exception 'Apply migrations through 016 first'; end if;
end; $$;
create table public.entitlements (
  user_id uuid primary key references auth.users(id) on delete cascade,
  plan text not null check (plan in ('pro','max')),
  expires_at timestamptz not null,
  updated_at timestamptz not null default now()
);
create table public.redemption_codes (
  id uuid primary key default gen_random_uuid(),
  code_hash bytea not null unique check (octet_length(code_hash) = 32),
  kind text not null check (kind in ('kits_10','kits_100','pro_month','max_month')),
  created_at timestamptz not null default now(),
  created_from text not null,
  redeemed_by uuid references auth.users(id),
  redeemed_at timestamptz,
  check ((redeemed_by is null) = (redeemed_at is null))
);
create index redemption_codes_user_idx on public.redemption_codes(redeemed_by) where redeemed_by is not null;
alter table public.entitlements enable row level security;
alter table public.redemption_codes enable row level security;
revoke all on public.entitlements, public.redemption_codes from public, anon, authenticated, service_role;
grant insert on public.redemption_codes to service_role;
alter table public.daily_usage
  add column plan_flash_used integer not null default 0 check (plan_flash_used between 0 and 30),
  add column plan_strong_used integer not null default 0 check (plan_strong_used between 0 and 20);
alter table public.credit_reservations drop constraint credit_reservations_kind_check;
alter table public.credit_reservations add constraint credit_reservations_kind_check
  check (kind in ('fixed','question','metered_question','note_import','plan_strong')) not valid;
alter table public.credit_reservations drop constraint credit_reservations_source_check;
alter table public.credit_reservations drop constraint credit_reservations_kind_source_check;
alter table public.credit_reservations add constraint credit_reservations_source_check
  check (source in ('free','paid','import_free','question_free','welcome_question','plan_flash','plan_strong')) not valid;
alter table public.credit_reservations add constraint credit_reservations_kind_source_check check (
  (kind = 'fixed' and source in ('free','paid')) or
  (kind = 'question' and source in ('question_free','welcome_question','paid')) or
  (kind = 'metered_question' and source in ('plan_flash','question_free','welcome_question','paid')) or
  (kind = 'note_import' and source in ('paid','import_free')) or
  (kind = 'plan_strong' and source = 'plan_strong')) not valid;
create or replace function public.lock_credit_account(uid uuid) returns void
language plpgsql security definer set search_path = '' as $$
begin
  if uid is null then raise exception 'User required'; end if;
  perform pg_catalog.set_config('lock_timeout', '3000', true);
  insert into public.credit_accounts(user_id) values (uid) on conflict do nothing;
  perform 1 from public.credit_accounts a where a.user_id = uid for update;
  -- Only a never-started request can expire. A late worker must win start_usage
  -- before contacting the model, so it cannot spend an expired reservation.
  with expired as (
    update public.credit_reservations r set state = 'released', actual_pips = 0,
    actual_units = case when r.kind = 'metered_question' then 0 else null end,
    updated_at = clock_timestamp()
    where r.user_id = uid and r.state = 'reserved' and r.expires_at <= clock_timestamp()
    returning r.source, r.quota_day
  ), refunds as (select quota_day, count(*)::integer as n from expired
    where source = 'plan_flash' group by quota_day)
  update public.daily_usage d set plan_flash_used = d.plan_flash_used - refunds.n
    from refunds where d.user_id = uid and d.day = refunds.quota_day;
end;
$$;

create or replace function public.reserve_metered_question(uid uuid, operation uuid, maximum_units bigint) returns jsonb
language plpgsql security definer set search_path = '' as $$
declare
  previous public.credit_reservations%rowtype;
  today date := (clock_timestamp() at time zone 'UTC')::date;
  plan_used integer;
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
  select coalesce((select d.plan_flash_used from public.daily_usage d
    where d.user_id = uid and d.day = today), 0) into plan_used;
  if plan_used < 30 and exists (select 1 from public.entitlements e
      where e.user_id = uid and e.expires_at > clock_timestamp()) then
    allocation := 'plan_flash';
    insert into public.daily_usage(user_id, day, plan_flash_used) values (uid, today, 1)
      on conflict (user_id, day) do update set plan_flash_used = public.daily_usage.plan_flash_used + 1;
  elsif question_used + question_held < 5 then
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

create or replace function public.finish_metered_question(uid uuid, operation uuid, outcome text, charged_units bigint) returns jsonb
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
    if reservation.source = 'plan_flash' then
      update public.daily_usage d set plan_flash_used = d.plan_flash_used - 1
        where d.user_id = uid and d.day = reservation.quota_day;
    end if;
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

create or replace function public.get_credit_state(uid uuid, daily_limit integer) returns jsonb
language plpgsql security definer set search_path = '' as $$
declare balance_units bigint; held_units bigint; free_held bigint; used bigint; today date;
  questions_used bigint; questions_held bigint; utc_today date;
  active_plan text := 'free'; plan_expires timestamptz; flash_used integer; strong_used integer;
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
  select e.plan, e.expires_at into active_plan, plan_expires from public.entitlements e
    where e.user_id = uid and e.expires_at > clock_timestamp();
  active_plan := coalesce(active_plan, 'free');
  select coalesce((select d.plan_flash_used from public.daily_usage d where d.user_id = uid and d.day = utc_today), 0),
    coalesce((select d.plan_strong_used from public.daily_usage d where d.user_id = uid and d.day = utc_today), 0)
    into flash_used, strong_used;
  return jsonb_build_object('plan', active_plan, 'planExpiresAt', plan_expires,
    'planFlashLimit', case when active_plan <> 'free' then 30 else 0 end,
    'planFlashRemaining', case when active_plan <> 'free' then greatest(0, 30 - flash_used) else 0 end,
    'planStrongLimit', case when active_plan = 'max' then 20 else 0 end,
    'planStrongRemaining', case when active_plan = 'max' then greatest(0, 20 - strong_used) else 0 end,
    'freeQuestionsRemaining', greatest(0, 5 - questions_used - questions_held),
    'dailyFreeQuestionsLimit', 5, 'welcomeQuestionsRemaining', greatest(0, 100 - coalesce(welcome_used, 100) - welcome_held),
    'welcomeQuestionsLimit', case when welcome_used is null then 0 else 100 end,
    'balance', greatest(0, balance_units - held_units)::numeric / 10000000,
    'balanceUnits', greatest(0, balance_units - held_units), 'reservedUnits', held_units,
    'unitVersion', 1, 'currency', 'CNY', 'unitsPerYuan', 100000000, 'freeDeepseekRemaining', greatest(0, daily_limit - used - free_held),
    'reservedBalance', held_units::numeric / 10000000, 'enabled', true);
end;
$$;

create or replace function public.settle_hold(hold_id uuid, outcome text, note text) returns jsonb
language plpgsql security definer set search_path = '' as $$
declare
  target public.credit_reservations%rowtype;
  audit public.credit_hold_settlements%rowtype;
  uid uuid;
  maximum bigint;
  debit bigint := 0;
begin
  if hold_id is null or outcome is null or outcome not in ('charged', 'released')
     or note is null or char_length(btrim(note)) not between 1 and 2000 then
    raise exception 'Explicit hold, outcome and reconciliation note are required';
  end if;
  select r.user_id into uid from public.credit_reservations r where r.id = hold_id;
  if not found then raise exception 'Hold not found'; end if;
  -- Same account-first lock order as live writers, without expiring other holds.
  perform pg_catalog.set_config('lock_timeout', '3000', true);
  insert into public.credit_accounts(user_id) values (uid) on conflict do nothing;
  perform 1 from public.credit_accounts a where a.user_id = uid for update;
  select * into target from public.credit_reservations r where r.id = hold_id for update;
  select * into audit from public.credit_hold_settlements a where a.hold_id = settle_hold.hold_id;
  if found then
    if audit.outcome <> outcome or audit.note <> note then raise exception 'Hold settlement conflict'; end if;
    return to_jsonb(audit);
  end if;
  if target.state not in ('started', 'review') then raise exception 'Hold is not unresolved started work'; end if;
  maximum := case when target.kind = 'metered_question' then target.maximum_units
    else target.maximum_pips::bigint * 10000000 end;
  if outcome = 'charged' then
    -- With no measured-amount argument, charged always means the full held maximum.
    if target.source = 'paid' then
      if public.credit_balance_units(uid) < maximum then raise exception 'Ledger invariant failed'; end if;
      debit := maximum;
      if target.kind = 'metered_question' then
        insert into public.credit_unit_ledger(user_id, delta_units, reservation_id) values (uid, -debit, hold_id);
      else
        insert into public.credit_ledger(user_id, delta, reason, ref) values (uid, -target.maximum_pips,
          case when target.kind in ('fixed', 'question') then 'usage:deepseek' else 'usage:note_import' end, hold_id::text);
      end if;
    end if;
    if target.kind = 'fixed' then
      insert into public.daily_usage(user_id, day, deepseek_pips_used, claude_calls_used)
        values (uid, target.quota_day, target.maximum_pips, 0)
        on conflict (user_id, day) do update set deepseek_pips_used = public.daily_usage.deepseek_pips_used + excluded.deepseek_pips_used;
    elsif target.kind in ('question', 'metered_question') and target.source = 'question_free' then
      insert into public.daily_usage(user_id, day, question_calls_used) values (uid, target.quota_day, 1)
        on conflict (user_id, day) do update set question_calls_used = public.daily_usage.question_calls_used + 1;
    elsif target.kind in ('question', 'metered_question') and target.source = 'welcome_question' then
      update public.welcome_question_grants g set questions_used = g.questions_used + 1
        where g.user_id = uid and g.questions_used < 100;
      if not found then raise exception 'Welcome question grant invariant failed'; end if;
    elsif target.source = 'import_free' then
      insert into public.user_settings(user_id, ai_import_count) values (uid, 1)
        on conflict (user_id) do update set ai_import_count = public.user_settings.ai_import_count + 1;
    end if;
  end if;
  if outcome = 'released' and target.source = 'plan_flash' then
    update public.daily_usage d set plan_flash_used = greatest(0, d.plan_flash_used - 1)
      where d.user_id = uid and d.day = target.quota_day;
  end if;
  update public.credit_reservations r set state = case when outcome = 'charged' then 'settled' else 'released' end,
    actual_pips = case when outcome = 'charged' and target.kind <> 'metered_question' then target.maximum_pips else 0 end,
    actual_units = case when target.kind = 'metered_question' then case when outcome = 'charged' then maximum else 0 end end,
    updated_at = clock_timestamp() where r.id = hold_id;
  insert into public.credit_hold_settlements(hold_id, account, outcome, prior_state, prior_updated_at, units, charged_units, actor, note)
    values (hold_id, uid, outcome, target.state, target.updated_at, maximum, debit,
      jsonb_build_object('database_user', session_user, 'role', current_setting('role', true),
        'operator', nullif(current_setting('kairo.hold_operator', true), ''),
        'subject', nullif(current_setting('request.jwt.claims', true), '')::jsonb->>'sub'), note)
    returning * into audit;
  return to_jsonb(audit);
end;
$$;

-- Prepare the atomic Max quota primitives before the Grok API rollout.
create function public.reserve_plan_strong(uid uuid, operation uuid default gen_random_uuid()) returns integer
language plpgsql security definer set search_path = '' as $$
declare today date; used integer; previous public.credit_reservations%rowtype;
begin
  perform public.lock_credit_account(uid);
  today := (clock_timestamp() at time zone 'UTC')::date;
  select * into previous from public.credit_reservations r where r.id=operation;
  if found then
    if previous.user_id <> uid or previous.kind <> 'plan_strong' then raise exception 'Operation identifier conflict'; end if;
    if previous.state = 'released' then return -1; end if;
    select d.plan_strong_used into used from public.daily_usage d where d.user_id=uid and d.day=previous.quota_day;
    return 20-used;
  end if;
  if not exists (select 1 from public.entitlements e where e.user_id=uid and e.plan='max' and e.expires_at>clock_timestamp()) then return -1; end if;
  insert into public.daily_usage(user_id,day) values (uid,today) on conflict do nothing;
  update public.daily_usage d set plan_strong_used=d.plan_strong_used+1
    where d.user_id=uid and d.day=today and d.plan_strong_used<20 returning d.plan_strong_used into used;
  if not found then return -1; end if;
  -- A terminal row records the original UTC day and makes refunds idempotent.
  insert into public.credit_reservations(id,user_id,kind,source,quota_day,maximum_pips,actual_pips,state)
    values (operation,uid,'plan_strong','plan_strong',today,1,0,'settled');
  return 20-used;
end;
$$;
create function public.release_plan_strong(uid uuid, operation uuid) returns void
language plpgsql security definer set search_path = '' as $$
declare usage_day date;
begin
  perform public.lock_credit_account(uid);
  update public.credit_reservations r set state='released',updated_at=clock_timestamp()
    where r.id=operation and r.user_id=uid and r.kind='plan_strong' and r.state='settled'
    returning r.quota_day into usage_day;
  if found then
    update public.daily_usage d set plan_strong_used=d.plan_strong_used-1 where d.user_id=uid and d.day=usage_day;
  end if;
end;
$$;
revoke all on function public.reserve_plan_strong(uuid,uuid), public.release_plan_strong(uuid,uuid)
  from public, anon, authenticated;
grant execute on function public.reserve_plan_strong(uuid,uuid), public.release_plan_strong(uuid,uuid) to service_role;

create function public.redeem_code(uid uuid, code_hash_hex text, daily_limit integer default 200) returns jsonb
language plpgsql security definer set search_path = '' as $$
declare redemption public.redemption_codes%rowtype; current public.entitlements%rowtype;
  target_plan text; expiry timestamptz; kits integer := 0; state jsonb;
begin
  if daily_limit is null or daily_limit not between 0 and 1000000 then raise exception 'Invalid quota'; end if;
  if code_hash_hex is null or code_hash_hex !~ '^[0-9a-fA-F]{64}$' then
    return jsonb_build_object('ok',false,'code','REDEEM_INVALID');
  end if;
  -- All writers take the account lock before the code row; concurrent codes for one user serialize too.
  perform public.lock_credit_account(uid);
  select * into redemption from public.redemption_codes c where c.code_hash = decode(code_hash_hex, 'hex') for update;
  if not found then return jsonb_build_object('ok',false,'code','REDEEM_INVALID'); end if;
  if redemption.redeemed_at is not null then return jsonb_build_object('ok',false,'code','REDEEM_USED'); end if;
  if redemption.kind in ('kits_10','kits_100') then
    kits := case when redemption.kind = 'kits_10' then 1000 else 10000 end;
    insert into public.credit_ledger(user_id,delta,reason,ref)
      values (uid, kits / 10, 'redemption', redemption.id::text);
  else
    target_plan := case when redemption.kind = 'pro_month' then 'pro' else 'max' end;
    select * into current from public.entitlements e where e.user_id = uid;
    -- No conversion/downgrade: leave a Pro code unused while Max is active.
    if current.plan = 'max' and current.expires_at > now() and target_plan = 'pro' then
      return jsonb_build_object('ok',false,'code','REDEEM_NOT_APPLICABLE');
    end if;
    expiry := case when current.plan = target_plan then greatest(now(), current.expires_at) + interval '30 days'
      when current.plan = 'pro' and current.expires_at > now() and target_plan = 'max'
        then greatest(current.expires_at, now() + interval '30 days')
      else now() + interval '30 days' end;
    insert into public.entitlements(user_id,plan,expires_at) values (uid,target_plan,expiry)
      on conflict (user_id) do update set plan=excluded.plan, expires_at=excluded.expires_at, updated_at=now();
  end if;
  update public.redemption_codes c set redeemed_by=uid, redeemed_at=now() where c.id=redemption.id;
  state := public.get_credit_state(uid, daily_limit);
  return jsonb_build_object('ok',true,'kind',redemption.kind,'kitsAdded',kits,
    'plan',state->'plan','planExpiresAt',state->'planExpiresAt','credits',state);
end;
$$;
revoke all on function public.redeem_code(uuid,text,integer) from public, anon, authenticated;
grant execute on function public.redeem_code(uuid,text,integer) to service_role;
insert into public.schema_migrations(version) values (17);
notify pgrst, 'reload schema';
commit;

set lock_timeout = '3s';
set statement_timeout = '30s';
alter table public.credit_reservations validate constraint credit_reservations_kind_check;
alter table public.credit_reservations validate constraint credit_reservations_source_check;
alter table public.credit_reservations validate constraint credit_reservations_kind_source_check;
reset lock_timeout;
reset statement_timeout;
