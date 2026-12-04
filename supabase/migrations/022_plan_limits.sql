-- Daily abuse backstops: Basic 10, Pro 100, Max 200. Advanced Max stays at 20.
-- Deploy this API and verify /api/credits for a paid account before applying 022 after 021.
-- Before an API rollback, run supabase/rollbacks/022_plan_limits.sql first: the older API
-- rejects limits 100/200, breaking credits, scan reads and the Max gate. Reconcile usage
-- above 30 before that rollback; retain reservation and usage history.
begin;
set local lock_timeout = '3s';
set local statement_timeout = '30s';
do $$ begin
 if public.schema_version() <> 21 then raise exception 'Apply migrations through 021 first'; end if;
end; $$;
alter table public.daily_usage drop constraint daily_usage_plan_flash_used_check;
alter table public.daily_usage add constraint daily_usage_plan_flash_used_check
 check (plan_flash_used between 0 and 200) not valid;
create or replace function public.reserve_metered_question(uid uuid, operation uuid, maximum_units bigint) returns jsonb
language plpgsql security definer set search_path = '' as $$
declare
  previous public.credit_reservations%rowtype;
  today date := (clock_timestamp() at time zone 'UTC')::date;
  plan_used integer;
  plan_limit integer := 0;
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
  select case e.plan when 'pro' then 100 when 'max' then 200 else 0 end into plan_limit
    from public.entitlements e where e.user_id = uid and e.expires_at > clock_timestamp();
  if plan_used < coalesce(plan_limit, 0) then
    allocation := 'plan_flash';
    insert into public.daily_usage(user_id, day, plan_flash_used) values (uid, today, 1)
      on conflict (user_id, day) do update set plan_flash_used = public.daily_usage.plan_flash_used + 1;
  elsif question_used + question_held < 10 then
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

create or replace function public.get_credit_state(uid uuid, daily_limit integer) returns jsonb
language plpgsql security definer set search_path = '' as $$
declare balance_units bigint; held_units bigint; free_held bigint; used bigint; today date;
  questions_used bigint; questions_held bigint; utc_today date;
  active_plan text := 'free'; plan_expires timestamptz; flash_used integer; strong_used integer;
  flash_limit integer;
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
  flash_limit := case active_plan when 'pro' then 100 when 'max' then 200 else 0 end;
  return jsonb_build_object('plan', active_plan, 'planExpiresAt', plan_expires,
    'planFlashLimit', flash_limit,
    'planFlashRemaining', greatest(0, flash_limit - flash_used),
    'planStrongLimit', case when active_plan = 'max' then 20 else 0 end,
    'planStrongRemaining', case when active_plan = 'max' then greatest(0, 20 - strong_used) else 0 end,
    'freeQuestionsRemaining', greatest(0, 10 - questions_used - questions_held),
    'dailyFreeQuestionsLimit', 10, 'welcomeQuestionsRemaining', greatest(0, 100 - coalesce(welcome_used, 100) - welcome_held),
    'welcomeQuestionsLimit', case when welcome_used is null then 0 else 100 end,
    'balance', greatest(0, balance_units - held_units)::numeric / 10000000,
    'balanceUnits', greatest(0, balance_units - held_units), 'reservedUnits', held_units,
    'unitVersion', 1, 'currency', 'CNY', 'unitsPerYuan', 100000000, 'freeDeepseekRemaining', greatest(0, daily_limit - used - free_held),
    'reservedBalance', held_units::numeric / 10000000, 'enabled', true);
end;
$$;

-- CREATE OR REPLACE preserves existing function ownership and service-role grants.
insert into public.schema_migrations(version) values (22);
notify pgrst, 'reload schema';
commit;

set lock_timeout = '3s';
set statement_timeout = '30s';
alter table public.daily_usage validate constraint daily_usage_plan_flash_used_check;
reset lock_timeout;
reset statement_timeout;
