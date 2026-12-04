-- Apply after 025; independent of 022–024 and 026. Core readiness remains unchanged.
-- The home 观察仓 tab shows the server's daily picks (026), so the hand-added list goes. Deletes every user's watch
-- positions. The ledger keeps version 25; once 027 is installed, roll back 027 before 025.
begin;
set local lock_timeout = '3s';
set local statement_timeout = '30s';
do $$ begin
  if not exists(select 1 from public.schema_migrations where version = 25) then
    raise exception 'Apply migration 025 first';
  end if;
end $$;
drop trigger watch_positions_limit on public.watch_positions;
drop table public.watch_positions;
drop function public.watch_positions_limit();
insert into public.schema_migrations(version) values (27);
notify pgrst, 'reload schema';
commit;
