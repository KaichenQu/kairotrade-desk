-- Apply after 021; 022 is independent. Core readiness remains unchanged.
-- Rollback drops these two RPCs, strategy_signals and strategies.
begin;
set local lock_timeout = '3s';
set local statement_timeout = '30s';
do $$ begin
  if not exists(select 1 from public.schema_migrations where version = 21) then
    raise exception 'Apply migration 021 first';
  end if;
end $$;

create table public.strategies (
  id uuid primary key default gen_random_uuid(),
  slug text not null unique check (slug ~ '^[a-z0-9]+(-[a-z0-9]+)*$'),
  name text not null,
  owner_user_id uuid,
  visibility text not null check (visibility in ('public', 'private')),
  status text not null default 'active' check (status in ('draft', 'active')),
  definition jsonb not null check (jsonb_typeof(definition) = 'object'),
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now(),
  last_run_at timestamptz,
  last_bar_at timestamptz
);
create table public.strategy_signals (
  id uuid primary key default gen_random_uuid(),
  strategy_id uuid not null references public.strategies(id) on delete cascade,
  symbol text not null,
  direction text not null check (direction in ('long', 'short')),
  signal_at timestamptz not null,
  status text not null check (status in ('pending', 'open', 'target', 'stop', 'exit', 'unresolved')),
  reference_price numeric not null,
  entry_at timestamptz,
  entry_price numeric,
  stop_price numeric,
  target_price numeric,
  exit_at timestamptz,
  exit_price numeric,
  updated_at timestamptz not null default now(),
  unique (strategy_id, symbol, direction, signal_at)
);
create index strategy_signals_strategy_time_idx on public.strategy_signals(strategy_id, signal_at desc);
alter table public.strategies enable row level security;
alter table public.strategy_signals enable row level security;
revoke all on public.strategies, public.strategy_signals from anon, authenticated;
grant select, insert, update, delete on public.strategies, public.strategy_signals to service_role;

create function public.seed_builtin_strategy(p_definition jsonb) returns boolean
language sql security invoker set search_path = public, pg_temp as $$
 with seeded as (
  insert into public.strategies(slug, name, owner_user_id, visibility, status, definition)
  values ('c41-core-v2', p_definition->>'name', null, 'public', 'active', p_definition)
  on conflict (slug) do update set name = excluded.name, definition = excluded.definition,
    status = 'active', updated_at = now()
  where strategies.owner_user_id is null and (strategies.name, strategies.definition, strategies.owner_user_id, strategies.status)
    is distinct from (excluded.name, excluded.definition, null::uuid, 'active'::text)
  returning id
 )
 select exists(select 1 from public.strategies where slug='c41-core-v2' and owner_user_id is not null);
$$;

-- All computed strategies commit together, after every provider request has succeeded.
-- Row locks and conflict guards protect entry fields and terminal states on retries.
create function public.apply_strategy_run(payload jsonb) returns void
language plpgsql security invoker set search_path = public, pg_temp as $$
declare
  run jsonb;
  item jsonb;
  incoming public.strategy_signals;
  saved_id uuid;
  run_at timestamptz;
  bar_at timestamptz;
begin
  for run in select value from jsonb_array_elements(payload) loop
    saved_id := (run->>'strategy_id')::uuid;
    run_at := (run->>'last_run_at')::timestamptz;
    bar_at := (run->>'last_bar_at')::timestamptz;
    perform 1 from public.strategies where id = saved_id for update;
    if not found then raise exception 'Strategy missing'; end if;
    -- A late retry cannot regress a newer completed run.
    if exists(select 1 from public.strategies where id = saved_id and last_run_at > run_at) then continue; end if;
    delete from public.strategy_signals where strategy_id = saved_id and status = 'pending'
      and id in (select value::uuid from jsonb_array_elements_text(run->'delete_pending'));
    for item in select value from jsonb_array_elements(run->'signals') loop
      incoming := jsonb_populate_record(null::public.strategy_signals, item);
      if incoming.strategy_id is distinct from saved_id then raise exception 'Strategy mismatch'; end if;
      insert into public.strategy_signals (
        strategy_id, symbol, direction, signal_at, status, reference_price,
        entry_at, entry_price, stop_price, target_price, exit_at, exit_price
      ) values (
        saved_id, incoming.symbol, incoming.direction, incoming.signal_at, incoming.status, incoming.reference_price,
        incoming.entry_at, incoming.entry_price, incoming.stop_price, incoming.target_price, incoming.exit_at, incoming.exit_price
      ) on conflict (strategy_id, symbol, direction, signal_at) do update set
        status = excluded.status,
        entry_at = coalesce(strategy_signals.entry_at, excluded.entry_at),
        entry_price = case when strategy_signals.entry_at is not null then strategy_signals.entry_price else excluded.entry_price end,
        stop_price = excluded.stop_price, target_price = excluded.target_price,
        exit_at = excluded.exit_at, exit_price = excluded.exit_price, updated_at = now()
      where strategy_signals.status in ('pending', 'open')
        and not (strategy_signals.status = 'open' and excluded.status = 'pending')
        and (strategy_signals.status, strategy_signals.entry_at, strategy_signals.entry_price,
          strategy_signals.stop_price, strategy_signals.target_price, strategy_signals.exit_at, strategy_signals.exit_price)
          is distinct from (excluded.status, coalesce(strategy_signals.entry_at, excluded.entry_at),
          case when strategy_signals.entry_at is not null then strategy_signals.entry_price else excluded.entry_price end,
          excluded.stop_price, excluded.target_price, excluded.exit_at, excluded.exit_price);
    end loop;
    update public.strategies set last_run_at = run_at,
      last_bar_at = case when last_bar_at is null then bar_at else greatest(last_bar_at, bar_at) end,
      updated_at = now() where id = saved_id;
  end loop;
end;
$$;
revoke all on function public.seed_builtin_strategy(jsonb), public.apply_strategy_run(jsonb) from public, anon, authenticated;
grant execute on function public.seed_builtin_strategy(jsonb), public.apply_strategy_run(jsonb) to service_role;
insert into public.schema_migrations(version) values (23);
notify pgrst, 'reload schema';
commit;
