-- Only auth users created after this migration receive the lifetime grant.
-- Existing identities have no grant row and retain their prior entitlements.
begin;
set local lock_timeout = '3s';
set local statement_timeout = '30s';

-- An earlier production rollout used research_calls_used for the same counter.
-- Rename the column and its SQL callers together without resetting usage.
do $compat$
declare signature regprocedure; definition text; legacy boolean; canonical boolean;
begin
  select exists(select 1 from pg_attribute where attrelid = 'public.daily_usage'::regclass
    and attname = 'research_calls_used' and not attisdropped),
    exists(select 1 from pg_attribute where attrelid = 'public.daily_usage'::regclass
    and attname = 'question_calls_used' and not attisdropped) into legacy, canonical;
  if legacy and not canonical then
    alter table public.daily_usage rename column research_calls_used to question_calls_used;
    foreach signature in array array[
      'public.reserve_usage(uuid,uuid,text,integer,integer,integer)'::regprocedure,
      'public.finish_usage(uuid,uuid,text,integer)'::regprocedure,
      'public.get_credit_state(uuid,integer)'::regprocedure] loop
      definition := pg_get_functiondef(signature);
      execute replace(definition, 'research_calls_used', 'question_calls_used');
    end loop;
  elsif legacy or not canonical then
    raise exception 'Daily question counter requires reconciliation';
  end if;
end;
$compat$;

create table public.welcome_question_grants (
  user_id uuid primary key references auth.users(id) on delete cascade,
  questions_used integer not null default 0 check (questions_used between 0 and 100),
  granted_at timestamptz not null default now()
);
alter table public.welcome_question_grants enable row level security;
revoke all on table public.welcome_question_grants from public, anon, authenticated, service_role;

create function public.grant_welcome_questions() returns trigger
language plpgsql security definer set search_path = '' as $$
begin
  insert into public.welcome_question_grants(user_id) values (new.id);
  return new;
end;
$$;
revoke all on function public.grant_welcome_questions() from public, anon, authenticated, service_role;
create trigger grant_welcome_questions_on_auth_user_created
  after insert on auth.users for each row execute function public.grant_welcome_questions();

alter table public.credit_reservations drop constraint credit_reservations_source_check;
alter table public.credit_reservations drop constraint credit_reservations_kind_source_check;
alter table public.credit_reservations
  add constraint credit_reservations_source_check
    check (source in ('free', 'question_free', 'welcome_question', 'paid', 'import_free')) not valid;
alter table public.credit_reservations
  add constraint credit_reservations_kind_source_check
    check ((kind = 'fixed' and source in ('free', 'paid')) or
           (kind = 'question' and source in ('question_free', 'welcome_question', 'paid')) or
           (kind = 'note_import' and source in ('paid', 'import_free'))) not valid;
commit;

set lock_timeout = '3s';
set statement_timeout = '30s';
alter table public.credit_reservations validate constraint credit_reservations_source_check;
alter table public.credit_reservations validate constraint credit_reservations_kind_source_check;
reset lock_timeout;
reset statement_timeout;

begin;
set local lock_timeout = '3s';
set local statement_timeout = '30s';

create or replace function public.reserve_usage(uid uuid, operation uuid, usage_kind text,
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
  select coalesce(sum(l.delta), 0) into balance from public.credit_ledger l where l.user_id = uid;
  select coalesce(sum(r.maximum_pips) filter (where r.source = 'paid'), 0),
         coalesce(sum(r.maximum_pips) filter (where r.source = 'free' and r.quota_day = today), 0),
         count(*) filter (where r.source = 'import_free'),
         count(*) filter (where r.source = 'question_free' and r.quota_day = today),
         count(*) filter (where r.source = 'welcome_question')
    into held, free_held, import_held, question_held, welcome_held from public.credit_reservations r
    where r.user_id = uid and r.state in ('reserved', 'started', 'review');
  select coalesce((select case when usage_kind = 'question' then d.question_calls_used
    else d.deepseek_pips_used end from public.daily_usage d
    where d.user_id = uid and d.day = today), 0) into used;
  select coalesce((select u.ai_import_count from public.user_settings u where u.user_id = uid), 0) into imports;
  select g.questions_used into welcome_used from public.welcome_question_grants g where g.user_id = uid;
  if balance < 0 or used < 0 or imports < 0 then raise exception 'Existing credit state needs reconciliation'; end if;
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
  if allocation = 'paid' and balance - held < maximum then
    return jsonb_build_object('allowed', false, 'balance', greatest(0, balance - held), 'need', maximum);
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
    if (select coalesce(sum(l.delta), 0) from public.credit_ledger l where l.user_id = uid) < actual then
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
declare balance bigint; held bigint; free_held bigint; used bigint; today date;
  questions_used bigint; questions_held bigint; utc_today date;
  welcome_used integer; welcome_held bigint;
begin
  if daily_limit is null or daily_limit not between 0 and 1000000 then raise exception 'Invalid quota'; end if;
  perform public.lock_credit_account(uid);
  today := (clock_timestamp() at time zone 'America/Los_Angeles')::date;
  select coalesce(sum(l.delta), 0) into balance from public.credit_ledger l where l.user_id = uid;
  select coalesce(sum(r.maximum_pips) filter (where r.source = 'paid'), 0),
    coalesce(sum(r.maximum_pips) filter (where r.source = 'free' and r.quota_day = today), 0),
    count(*) filter (where r.source = 'welcome_question')
    into held, free_held, welcome_held from public.credit_reservations r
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
    'balance', greatest(0, balance - held), 'freeDeepseekRemaining', greatest(0, daily_limit - used - free_held),
    'reservedBalance', held, 'enabled', true);
end;
$$;
commit;
