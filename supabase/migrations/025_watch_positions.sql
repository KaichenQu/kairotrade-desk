-- Apply after 021; independent of 022–024. Core readiness remains unchanged.
-- The web client reads and writes these rows directly as the signed-in user, so the limits the form checks
-- (symbol format, opened date, 30 rows) are enforced here too. Rollback drops the table and the trigger function.
begin;
set local lock_timeout = '3s';
set local statement_timeout = '30s';
do $$ begin
  if not exists(select 1 from public.schema_migrations where version = 21) then
    raise exception 'Apply migration 021 first';
  end if;
end $$;

create table public.watch_positions (
  id uuid primary key default gen_random_uuid(),
  user_id uuid not null default auth.uid() references auth.users on delete cascade,
  -- Same pattern as INTRADAY_SYMBOL in web/src/lib/intradayStoreCore.ts.
  symbol text not null check (symbol ~ '^[A-Z0-9^][A-Z0-9.^=!-]{0,23}$'),
  entry_price numeric check (entry_price > 0),
  -- One day of slack: the browser's today can be ahead of the database's UTC date.
  opened_on date not null default current_date check (opened_on <= current_date + 1),
  created_at timestamptz not null default now(),
  unique (user_id, symbol)
);

-- KT030 is the client's signal for its limit message. The advisory lock serialises one user's concurrent adds.
create function public.watch_positions_limit() returns trigger
language plpgsql security invoker set search_path = public, pg_temp as $$
begin
  perform pg_advisory_xact_lock(hashtext('watch_positions:' || new.user_id::text));
  if (select count(*) from public.watch_positions where user_id = new.user_id) >= 30 then
    raise exception 'Watch positions are limited to 30 per user' using errcode = 'KT030';
  end if;
  return new;
end;
$$;
create trigger watch_positions_limit before insert on public.watch_positions
  for each row execute function public.watch_positions_limit();

alter table public.watch_positions enable row level security;
create policy watch_positions_own on public.watch_positions for all to authenticated
  using (auth.uid() = user_id) with check (auth.uid() = user_id);
revoke all on public.watch_positions from anon, authenticated;
-- Same shape as watchlist (020): own-row DML for the web client; there is no edit, so no update. The API never reads it.
grant select, insert, delete on public.watch_positions to authenticated;
revoke all on function public.watch_positions_limit() from public, anon;
insert into public.schema_migrations(version) values (25);
notify pgrst, 'reload schema';
commit;
