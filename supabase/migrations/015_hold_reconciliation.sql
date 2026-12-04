-- Manual reconciliation only; no scheduled job may call settle_hold.
begin;
set local lock_timeout = '3s';
set local statement_timeout = '30s';
do $$ begin
  if public.schema_version() <> 14 then
    raise exception 'Apply migrations 001 through 014 before hold reconciliation';
  end if;
end; $$;

-- Snapshot identifiers survive account deletion; service callers cannot rewrite history.
create table public.credit_hold_settlements (
  hold_id uuid primary key,
  account uuid not null,
  outcome text not null check (outcome in ('charged', 'released')),
  prior_state text not null check (prior_state in ('started', 'review')),
  prior_updated_at timestamptz not null,
  units bigint not null check (units > 0),
  charged_units bigint not null check (charged_units between 0 and units),
  actor jsonb not null,
  settled_at timestamptz not null default clock_timestamp(),
  note text not null check (char_length(btrim(note)) between 1 and 2000)
);
alter table public.credit_hold_settlements enable row level security;
revoke all on public.credit_hold_settlements from public, anon, authenticated, service_role;
create index credit_reservations_stuck_idx on public.credit_reservations(updated_at, id)
  where state in ('started', 'review');

create function public.report_stuck_holds(older_than interval)
returns table(hold_id uuid, account uuid, units bigint, kind text, source text,
  state text, created_at timestamptz, last_event timestamptz)
language plpgsql stable security definer set search_path = '' as $$
begin
  if older_than is null or older_than <= interval '0' then
    raise exception 'A positive hold age is required';
  end if;
  return query select r.id, r.user_id,
    case when r.kind = 'metered_question' then r.maximum_units else r.maximum_pips::bigint * 10000000 end,
    r.kind, r.source, r.state, r.created_at, r.updated_at
    from public.credit_reservations r
    where r.state in ('started', 'review') and r.updated_at < statement_timestamp() - older_than
    order by r.updated_at, r.id;
end;
$$;

create function public.settle_hold(hold_id uuid, outcome text, note text) returns jsonb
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
revoke all on function public.report_stuck_holds(interval), public.settle_hold(uuid, text, text)
  from public, anon, authenticated, service_role;
grant execute on function public.report_stuck_holds(interval), public.settle_hold(uuid, text, text) to service_role;
insert into public.schema_migrations(version) values (15);
notify pgrst, 'reload schema';
commit;
