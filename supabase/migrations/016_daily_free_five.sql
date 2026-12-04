-- Daily question grants reset at UTC midnight; welcome and legacy quotas stay unchanged.
-- Rollback requires re-applying the prior function bodies from 011.
begin;
set local lock_timeout = '3s';
set local statement_timeout = '30s';
do $$ begin
  if public.schema_version() <> 15 then
    raise exception 'Apply migrations 001 through 015 before reducing the daily question grant';
  end if;
end; $$;

-- CREATE OR REPLACE preserves the existing function owners and execution grants.
create or replace function public.reserve_metered_question(uid uuid, operation uuid, maximum_units bigint) returns jsonb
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
  if question_used + question_held < 5 then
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
  if usage_kind = 'question' and used + question_held < 5 then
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
  return jsonb_build_object('freeQuestionsRemaining', greatest(0, 5 - questions_used - questions_held),
    'dailyFreeQuestionsLimit', 5, 'welcomeQuestionsRemaining', greatest(0, 100 - coalesce(welcome_used, 100) - welcome_held),
    'welcomeQuestionsLimit', case when welcome_used is null then 0 else 100 end,
    'balance', greatest(0, balance_units - held_units)::numeric / 10000000,
    'balanceUnits', greatest(0, balance_units - held_units), 'reservedUnits', held_units,
    'unitVersion', 1, 'currency', 'CNY', 'unitsPerYuan', 100000000, 'freeDeepseekRemaining', greatest(0, daily_limit - used - free_held),
    'reservedBalance', held_units::numeric / 10000000, 'enabled', true);
end;
$$;

insert into public.schema_migrations(version) values (16);
notify pgrst, 'reload schema';
commit;
