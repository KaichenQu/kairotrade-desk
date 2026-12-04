-- Apply after 021; independent of 022–025. Core readiness remains unchanged.
-- One row per NYSE session holds that session's daily watch picks (at most two, possibly none). The API writes and reads
-- it with the service role only and serves a cached copy; browsers never reach the table. Rollback drops the table.
begin;
set local lock_timeout = '3s';
set local statement_timeout = '30s';
do $$ begin
  if not exists(select 1 from public.schema_migrations where version = 21) then
    raise exception 'Apply migration 021 first';
  end if;
end $$;

create table public.watch_picks (
  pick_date date primary key,
  -- [{"symbol": "AAPL", "close": 231.25}], ranked; the close is the pick session's daily close.
  picks jsonb not null default '[]'::jsonb check (jsonb_typeof(picks) = 'array' and jsonb_array_length(picks) <= 2),
  generated_at timestamptz not null default now()
);

alter table public.watch_picks enable row level security;
revoke all on public.watch_picks from anon, authenticated, service_role;
-- A rerun for the same session inserts with on conflict do nothing, so insert and select are all the API needs.
grant select, insert on public.watch_picks to service_role;
insert into public.schema_migrations(version) values (26);
notify pgrst, 'reload schema';
commit;
