-- Exhausted daily fixed grants return a denial instead of raising, so callers can answer 429.
-- Apply after 018; core readiness remains 17 because an older body still fails closed as 503.
-- Rollback requires re-applying the reserve_usage body from 016.
begin;
set local lock_timeout = '3s';
set local statement_timeout = '30s';
do $$ begin
  if public.schema_version() <> 18 then raise exception 'Apply migrations through 018 first'; end if;
end; $$;

-- CREATE OR REPLACE preserves the existing function owners and execution grants.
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
    return jsonb_build_object('allowed', false, 'code', 'FREE_DAILY_EXHAUSTED',
      'resetAt', (today + 1)::timestamp at time zone 'America/Los_Angeles');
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

insert into public.schema_migrations(version) values (19);
notify pgrst, 'reload schema';
commit;
