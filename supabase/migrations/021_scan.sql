-- Apply after 020; core readiness remains unchanged. Rollback drops the scan RPCs and tables.
begin;
set local lock_timeout = '3s';
set local statement_timeout = '30s';
do $$ begin
  if public.schema_version() <> 20 then raise exception 'Apply migrations through 020 first'; end if;
end; $$;

create table public.scan_runs (
  id uuid primary key default gen_random_uuid(),
  trade_date date not null,
  phase text not null check (phase in ('intraday', 'final')),
  feed text not null check (feed in ('delayed_sip', 'sip')),
  generated_at timestamptz not null,
  options_flow_enabled boolean not null default false,
  excluded jsonb not null default '[]'::jsonb check (jsonb_typeof(excluded) = 'array'),
  excluded_counts jsonb not null default '{}'::jsonb check (jsonb_typeof(excluded_counts) = 'object'),
  coverage jsonb not null default '{}'::jsonb check (jsonb_typeof(coverage) = 'object'),
  free_prompt_tokens bigint not null default 0 check (free_prompt_tokens >= 0),
  free_completion_tokens bigint not null default 0 check (free_completion_tokens >= 0),
  free_estimated_cost numeric not null default 0 check (free_estimated_cost >= 0),
  free_comment_status text not null,
  paid_prompt_tokens bigint not null default 0 check (paid_prompt_tokens >= 0),
  paid_completion_tokens bigint not null default 0 check (paid_completion_tokens >= 0),
  paid_estimated_cost numeric not null default 0 check (paid_estimated_cost >= 0),
  paid_comment_status text not null,
  unique (trade_date, phase)
);
create table public.scan_candidates (
  run_id uuid not null references public.scan_runs(id) on delete cascade,
  rank integer not null check (rank between 1 and 20),
  ticker text not null,
  name text not null,
  setup text not null check (setup in ('A', 'B')),
  sources text[] not null,
  price numeric not null,
  change_pct numeric not null,
  rvol numeric not null,
  entry numeric not null,
  no_chase numeric not null,
  stop numeric not null,
  r numeric not null,
  r_pct numeric not null,
  target1 numeric not null,
  max_hold_days integer not null,
  flags text[] not null,
  decimals integer not null check (decimals in (2, 3)),
  open numeric not null,
  high numeric not null,
  low numeric not null,
  vwap numeric,
  volume numeric not null,
  avg_volume numeric not null,
  atr14 numeric not null,
  sma10 numeric,
  sma50 numeric,
  sma200 numeric,
  market_cap numeric,
  previous_close numeric not null,
  bar_at timestamptz not null,
  free_quality text check (free_quality in ('A', 'B', 'C')),
  free_catalyst text,
  free_risk_flags text[],
  free_comment_zh text check (length(free_comment_zh) <= 60),
  paid_quality text check (paid_quality in ('A', 'B', 'C')),
  paid_catalyst text,
  paid_risk_flags text[],
  paid_comment_zh text check (length(paid_comment_zh) <= 60),
  primary key (run_id, rank),
  unique (run_id, ticker)
);
alter table public.scan_runs enable row level security;
alter table public.scan_candidates enable row level security;
revoke all on public.scan_runs, public.scan_candidates from anon, authenticated;
grant select, insert, update, delete on public.scan_runs, public.scan_candidates to service_role;

-- One transaction replaces both the run and its candidates. Reruns retain already-spent comment costs.
create function public.replace_scan_run(payload jsonb) returns void
language plpgsql security invoker set search_path = public, pg_temp as $$
declare
  incoming public.scan_runs;
  saved_id uuid;
  item jsonb;
begin
  incoming := jsonb_populate_record(null::public.scan_runs, payload->'run');
  insert into public.scan_runs (
    trade_date, phase, feed, generated_at, options_flow_enabled, excluded, excluded_counts, coverage,
    free_prompt_tokens, free_completion_tokens, free_estimated_cost, free_comment_status,
    paid_prompt_tokens, paid_completion_tokens, paid_estimated_cost, paid_comment_status
  ) values (
    incoming.trade_date, incoming.phase, incoming.feed, incoming.generated_at, incoming.options_flow_enabled, incoming.excluded, coalesce(incoming.excluded_counts,'{}'::jsonb),
    coalesce(incoming.coverage,'{}'::jsonb),
    incoming.free_prompt_tokens, incoming.free_completion_tokens, incoming.free_estimated_cost, incoming.free_comment_status,
    incoming.paid_prompt_tokens, incoming.paid_completion_tokens, incoming.paid_estimated_cost, incoming.paid_comment_status
  ) on conflict (trade_date, phase) do update set
    feed = excluded.feed, generated_at = excluded.generated_at,
    options_flow_enabled = excluded.options_flow_enabled, excluded = excluded.excluded, excluded_counts = excluded.excluded_counts,
    coverage = excluded.coverage,
    free_prompt_tokens = scan_runs.free_prompt_tokens + excluded.free_prompt_tokens,
    free_completion_tokens = scan_runs.free_completion_tokens + excluded.free_completion_tokens,
    free_estimated_cost = scan_runs.free_estimated_cost + excluded.free_estimated_cost,
    free_comment_status = excluded.free_comment_status,
    paid_prompt_tokens = scan_runs.paid_prompt_tokens + excluded.paid_prompt_tokens,
    paid_completion_tokens = scan_runs.paid_completion_tokens + excluded.paid_completion_tokens,
    paid_estimated_cost = scan_runs.paid_estimated_cost + excluded.paid_estimated_cost,
    paid_comment_status = excluded.paid_comment_status
  returning id into saved_id;
  delete from public.scan_candidates where run_id = saved_id;
  for item in select value from jsonb_array_elements(payload->'candidates') loop
    insert into public.scan_candidates select (jsonb_populate_record(null::public.scan_candidates,
      item || jsonb_build_object('run_id', saved_id))).*;
  end loop;
end;
$$;
revoke all on function public.replace_scan_run(jsonb) from public, anon, authenticated;
grant execute on function public.replace_scan_run(jsonb) to service_role;
-- Charges survive failed/canceled runs; an unsettled reservation remains fully charged.
create table public.scan_comment_charges (
  id uuid primary key default gen_random_uuid(),
  month date not null check (extract(day from month) = 1),
  tier text not null check (tier in ('free', 'paid')),
  cost numeric not null check (cost >= 0),
  prompt_tokens bigint not null default 0 check (prompt_tokens >= 0),
  completion_tokens bigint not null default 0 check (completion_tokens >= 0),
  settled boolean not null default false
);
create index scan_comment_charges_month_idx on public.scan_comment_charges(month);
alter table public.scan_comment_charges enable row level security;
revoke all on public.scan_comment_charges from anon, authenticated;
grant select, insert, update on public.scan_comment_charges to service_role;
create function public.reserve_scan_comment(p_month date, p_tier text, p_cost numeric, p_budget numeric) returns uuid
language plpgsql security invoker set search_path = public, pg_temp as $$
declare charge_id uuid;
begin
  if p_tier not in ('free', 'paid') or p_cost <= 0 or p_budget < 0 then
    raise exception 'Invalid scan comment reservation';
  end if;
  perform pg_advisory_xact_lock(232021);
  if coalesce((select sum(cost) from public.scan_comment_charges where month=p_month and tier=p_tier),0) + p_cost > p_budget then
    return null;
  end if;
  insert into public.scan_comment_charges(month,tier,cost) values(p_month,p_tier,p_cost) returning id into charge_id;
  return charge_id;
end;
$$;
create function public.settle_scan_comment(p_id uuid, p_prompt_tokens bigint, p_completion_tokens bigint, p_cost numeric) returns void
language sql security invoker set search_path = public, pg_temp as $$
  update public.scan_comment_charges set cost=p_cost, prompt_tokens=p_prompt_tokens,
    completion_tokens=p_completion_tokens, settled=true where id=p_id and not settled;
$$;
create function public.scan_month_cost(p_month date) returns jsonb
language sql stable security invoker set search_path = public, pg_temp as $$
  select jsonb_build_object(
    'free', coalesce(sum(cost) filter(where tier='free'), 0),
    'paid', coalesce(sum(cost) filter(where tier='paid'), 0))
  from public.scan_comment_charges where month=p_month;
$$;
revoke all on function public.reserve_scan_comment(date,text,numeric,numeric), public.settle_scan_comment(uuid,bigint,bigint,numeric), public.scan_month_cost(date) from public, anon, authenticated;
grant execute on function public.reserve_scan_comment(date,text,numeric,numeric), public.settle_scan_comment(uuid,bigint,bigint,numeric), public.scan_month_cost(date) to service_role;
insert into public.schema_migrations(version) values (21);
notify pgrst, 'reload schema';
commit;
