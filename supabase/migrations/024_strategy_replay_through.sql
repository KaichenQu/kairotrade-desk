-- Apply after 023, before the API deploy. Old save payloads remain valid.
-- Core readiness is unchanged; rollback removes only replay progress.
begin;
set local lock_timeout = '3s';
set local statement_timeout = '30s';
do $$ begin
 if not exists(select 1 from public.schema_migrations where version = 23) then
  raise exception 'Apply migration 023 first';
 end if;
end $$;

alter table public.strategy_signals add column replay_through timestamptz;

create or replace function public.apply_strategy_run(payload jsonb) returns void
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
        entry_at, entry_price, stop_price, target_price, exit_at, exit_price, replay_through
      ) values (
        saved_id, incoming.symbol, incoming.direction, incoming.signal_at, incoming.status, incoming.reference_price,
        incoming.entry_at, incoming.entry_price, incoming.stop_price, incoming.target_price, incoming.exit_at, incoming.exit_price, incoming.replay_through
      ) on conflict (strategy_id, symbol, direction, signal_at) do update set
        status = excluded.status,
        entry_at = coalesce(strategy_signals.entry_at, excluded.entry_at),
        entry_price = case when strategy_signals.entry_at is not null then strategy_signals.entry_price else excluded.entry_price end,
        stop_price = excluded.stop_price, target_price = excluded.target_price,
        exit_at = excluded.exit_at, exit_price = excluded.exit_price,
        replay_through = greatest(strategy_signals.replay_through, excluded.replay_through), updated_at = now()
      where strategy_signals.status in ('pending', 'open')
        and not (strategy_signals.status = 'open' and excluded.status = 'pending')
        and (strategy_signals.status, strategy_signals.entry_at, strategy_signals.entry_price,
          strategy_signals.stop_price, strategy_signals.target_price, strategy_signals.exit_at, strategy_signals.exit_price,
          strategy_signals.replay_through)
          is distinct from (excluded.status, coalesce(strategy_signals.entry_at, excluded.entry_at),
          case when strategy_signals.entry_at is not null then strategy_signals.entry_price else excluded.entry_price end,
          excluded.stop_price, excluded.target_price, excluded.exit_at, excluded.exit_price,
          greatest(strategy_signals.replay_through, excluded.replay_through));
    end loop;
    update public.strategies set last_run_at = run_at,
      last_bar_at = case when last_bar_at is null then bar_at else greatest(last_bar_at, bar_at) end,
      updated_at = now() where id = saved_id;
  end loop;
end;
$$;
revoke all on function public.apply_strategy_run(jsonb) from public, anon, authenticated;
grant execute on function public.apply_strategy_run(jsonb) to service_role;
insert into public.schema_migrations(version) values (24);
notify pgrst, 'reload schema';
commit;
