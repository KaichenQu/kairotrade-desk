-- Append-only audit log: every debit/credit event for a user
create table if not exists public.credit_ledger (
  id         uuid primary key default gen_random_uuid(),
  user_id    uuid not null references auth.users(id) on delete cascade,
  delta      int  not null,
  reason     text not null,
  ref        text,
  created_at timestamptz default now() not null
);

alter table public.credit_ledger enable row level security;

create policy "Users can view own ledger"
  on public.credit_ledger for select
  using (auth.uid() = user_id);

-- Per-user, per-day counters for the free grant window
-- day is stored in America/Los_Angeles (PT) so reset aligns with US trading day
create table if not exists public.daily_usage (
  user_id            uuid not null references auth.users(id) on delete cascade,
  day                date not null,
  deepseek_pips_used int  not null default 0,
  claude_calls_used  int  not null default 0,
  primary key (user_id, day)
);

alter table public.daily_usage enable row level security;

create policy "Users can view own daily usage"
  on public.daily_usage for select
  using (auth.uid() = user_id);

-- Returns the current Pips balance for a user (sum of all ledger deltas)
create or replace function public.get_balance(uid uuid)
returns int language sql stable security definer as $$
  select coalesce(sum(delta), 0)::int
  from public.credit_ledger
  where user_id = uid;
$$;

-- Atomically increment the DeepSeek pips-used counter for today (PT timezone)
create or replace function public.increment_deepseek_usage(uid uuid, pips int)
returns void language plpgsql security definer as $$
begin
  insert into public.daily_usage (user_id, day, deepseek_pips_used, claude_calls_used)
  values (uid, (now() at time zone 'America/Los_Angeles')::date, pips, 0)
  on conflict (user_id, day) do update
    set deepseek_pips_used = daily_usage.deepseek_pips_used + excluded.deepseek_pips_used;
end;
$$;

-- Atomically increment the Claude calls counter for today (PT timezone)
create or replace function public.increment_claude_usage(uid uuid)
returns void language plpgsql security definer as $$
begin
  insert into public.daily_usage (user_id, day, deepseek_pips_used, claude_calls_used)
  values (uid, (now() at time zone 'America/Los_Angeles')::date, 0, 1)
  on conflict (user_id, day) do update
    set claude_calls_used = daily_usage.claude_calls_used + 1;
end;
$$;

-- Returns today's usage row for a user (or zeros if none yet)
create or replace function public.get_daily_usage(uid uuid)
returns table(deepseek_pips_used int, claude_calls_used int) language sql stable security definer as $$
  select
    coalesce(deepseek_pips_used, 0),
    coalesce(claude_calls_used, 0)
  from public.daily_usage
  where user_id = uid
    and day = (now() at time zone 'America/Los_Angeles')::date;
$$;
