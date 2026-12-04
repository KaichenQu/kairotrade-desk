#!/bin/sh
# Disposable database only; wait for both operators behind an existing account lock.
set -eu
scratch=$(mktemp -d "${TMPDIR:?private fixture tmp required}/hold-race.XXXXXX")
controller= worker_a= worker_b=
cleanup() {
  status=$?
  for child in "$controller" "$worker_a" "$worker_b"; do
    if [ -n "$child" ]; then kill "$child" 2>/dev/null || :; wait "$child" 2>/dev/null || :; fi
  done
  if [ "$status" != 0 ]; then
    for diagnostic in "$scratch"/*.err; do [ ! -s "$diagnostic" ] || cat "$diagnostic" >&2; done
  fi
  rm -rf "$scratch"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM
sql() { psql -X -qAt -v ON_ERROR_STOP=1 -d kairo_atomic_fixture "$@"; }
uid=$(sql -c 'select gen_random_uuid()')
hold=$(sql -c 'select gen_random_uuid()')
sql <<SQL >"$scratch/setup.out" 2>"$scratch/setup.err"
insert into auth.users(id,email) values ('$uid','$uid@example.test');
insert into public.credit_accounts(user_id) values ('$uid');
insert into public.credit_ledger(user_id,delta,reason) values ('$uid',1,'fixture');
insert into public.credit_reservations(id,user_id,kind,source,quota_day,maximum_pips,maximum_units,state)
  values ('$hold','$uid','metered_question','paid',current_date,1,4206,'review');
SQL
cat >"$scratch/controller.sql" <<SQL
set application_name='hold_controller';
begin;
select 1 from public.credit_accounts where user_id='$uid' for update;
do \$barrier\$
declare arrived integer;
begin
  for attempt in 1..250 loop
    select count(*) into arrived from pg_catalog.pg_stat_activity where datname=current_database()
      and application_name in ('hold_worker_a','hold_worker_b') and wait_event_type='Lock';
    if arrived=2 then return; end if;
    perform pg_sleep(0.01);
    perform pg_stat_clear_snapshot();
  end loop;
  raise exception 'Both settlements must wait for the account lock';
end;
\$barrier\$;
commit;
SQL
sql -f "$scratch/controller.sql" >"$scratch/controller.out" 2>"$scratch/controller.err" & controller=$!
ready=0
for attempt in $(seq 1 100); do
  ready=$(sql -c "select count(*) from pg_catalog.pg_locks l join pg_catalog.pg_stat_activity a on a.pid=l.pid where a.application_name='hold_controller' and l.locktype='transactionid' and l.mode='ExclusiveLock' and l.granted")
  [ "$ready" != 1 ] || break
  sleep 0.01
done
[ "$ready" = 1 ] || exit 1
for worker in a b; do
  cat >"$scratch/$worker.sql" <<SQL
set application_name='hold_worker_$worker';
begin;
set local role service_role;
select public.settle_hold('$hold','charged','Same verified evidence');
commit;
SQL
done
sql -f "$scratch/a.sql" >"$scratch/a.out" 2>"$scratch/a.err" & worker_a=$!
sql -f "$scratch/b.sql" >"$scratch/b.out" 2>"$scratch/b.err" & worker_b=$!
wait "$controller"; controller=
wait "$worker_a"; worker_a=
wait "$worker_b"; worker_b=
sql <<SQL >"$scratch/assert.out" 2>"$scratch/assert.err"
select fixture.assert_true(public.credit_balance_units('$uid')=9995794);
select fixture.assert_true((select count(*) from public.credit_unit_ledger where reservation_id='$hold')=1);
select fixture.assert_true((select count(*) from public.credit_hold_settlements where hold_id='$hold')=1);
SQL
cmp "$scratch/a.out" "$scratch/b.out"
echo 'PASS concurrent manual settlement waits for account lock and debits/audits once'
