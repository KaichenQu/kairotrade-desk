#!/bin/sh
# Disposable PostgreSQL fixture only; inherited PGHOST is a private socket.
set -eu
DB=kairo_atomic_fixture
SOCKET=${PGHOST:?private socket required}
case "$SOCKET" in /*) ;; *) exit 1 ;; esac
scratch=$(mktemp -d "${TMPDIR:-/tmp}/metered-race.XXXXXX")
controller=
worker_a=
worker_b=
batch_workers=
cleanup() {
  status=$?
  for child in "$controller" "$worker_a" "$worker_b" $batch_workers; do
    if [ -n "$child" ]; then kill "$child" 2>/dev/null || :; wait "$child" 2>/dev/null || :; fi
  done
  if [ "$status" != 0 ]; then
    for diagnostic in "$scratch"/*.err; do [ ! -s "$diagnostic" ] || cat "$diagnostic" >&2; done
  fi
  rm -rf "$scratch"
  return "$status"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM
sql() { psql -X -qAt -v ON_ERROR_STOP=1 -h "$SOCKET" -d "$DB" "$@"; }

for scenario in paid daily welcome; do
  uid=$(sql -c 'select gen_random_uuid()')
  gate=$(sql -c "select (hashtext('$uid')::bigint & 2147483647)")
  sql <<SQL >"$scratch/setup.out" 2>"$scratch/setup.err"
insert into auth.users(id,email) values ('$uid','$uid@example.test');
SQL
  case "$scenario" in
    paid)
      sql <<SQL >"$scratch/setup.out" 2>"$scratch/setup.err"
delete from public.welcome_question_grants where user_id='$uid';
insert into public.daily_usage(user_id,day,question_calls_used) values ('$uid',(clock_timestamp() at time zone 'UTC')::date,5);
insert into public.credit_ledger(user_id,delta,reason) values ('$uid',1,'fixture');
SQL
      expected_source=paid ;;
    daily)
      sql -c "delete from public.welcome_question_grants where user_id='$uid'" >"$scratch/setup.out" 2>"$scratch/setup.err"
      sql -c "insert into public.daily_usage(user_id,day,question_calls_used) values ('$uid',(clock_timestamp() at time zone 'UTC')::date,4)" >"$scratch/setup.out" 2>"$scratch/setup.err"
      expected_source=question_free ;;
    welcome)
      sql -c "update public.welcome_question_grants set questions_used=99 where user_id='$uid'; insert into public.daily_usage(user_id,day,question_calls_used) values ('$uid',(clock_timestamp() at time zone 'UTC')::date,5)" >"$scratch/setup.out" 2>"$scratch/setup.err"
      expected_source=welcome_question ;;
  esac
  cat >"$scratch/controller.sql" <<SQL
set application_name='metered_controller_$scenario';
select pg_advisory_lock($gate);
do \$barrier\$
declare arrived integer; attempt integer;
begin
  for attempt in 1..500 loop
    select count(*) into arrived from pg_catalog.pg_stat_activity
      where datname=current_database() and application_name in ('metered_${scenario}_a','metered_${scenario}_b')
        and wait_event_type='Lock' and wait_event='advisory';
    if arrived=2 then perform pg_advisory_unlock($gate); return; end if;
    perform pg_sleep(0.01);
    perform pg_stat_clear_snapshot();
  end loop;
  raise exception 'Metered workers did not reach barrier';
end;
\$barrier\$;
SQL
  sql -f "$scratch/controller.sql" >"$scratch/controller.out" 2>"$scratch/controller.err" & controller=$!
  ready=0
  attempt=0
  while [ "$attempt" -lt 50 ]; do
    ready=$(sql -c "select count(*) from pg_catalog.pg_locks l join pg_catalog.pg_stat_activity a on a.pid=l.pid where a.datname=current_database() and a.application_name='metered_controller_$scenario' and l.locktype='advisory' and l.mode='ExclusiveLock' and l.granted")
    [ "$ready" != 1 ] || break
    attempt=$((attempt + 1))
    sleep 0.01
  done
  [ "$ready" = 1 ] || exit 1
  for worker in a b; do
    cat >"$scratch/$worker.sql" <<SQL
set application_name='metered_${scenario}_$worker';
begin;
set local role service_role;
select pg_advisory_xact_lock_shared($gate);
select public.reserve_metered_question('$uid',gen_random_uuid(),7000000);
commit;
SQL
  done
  sql -f "$scratch/a.sql" >"$scratch/a.out" 2>"$scratch/a.err" & worker_a=$!
  sql -f "$scratch/b.sql" >"$scratch/b.out" 2>"$scratch/b.err" & worker_b=$!
  wait "$controller"; controller=
  wait "$worker_a"; worker_a=
  wait "$worker_b"; worker_b=
  sql <<SQL >"$scratch/assert.out" 2>"$scratch/assert.err"
select fixture.assert_true((select count(*) from public.credit_reservations where user_id='$uid' and kind='metered_question')=1);
select fixture.assert_true((select count(*) from public.credit_reservations where user_id='$uid' and source='$expected_source')=1);
SQL
  sql -c "select format('select fixture.assert_true(public.start_usage(%L,%L)); select public.finish_metered_question(%L,%L,%L,%s);', '$uid',id,'$uid',id,'succeeded',4206) from public.credit_reservations where user_id='$uid';" >"$scratch/settle.sql"
  { printf '%s\n' 'set role service_role;'; cat "$scratch/settle.sql"; } | sql >"$scratch/settle.out" 2>"$scratch/settle.err"
  if [ "$scenario" = paid ]; then
    sql <<SQL >"$scratch/assert.out" 2>"$scratch/assert.err"
select fixture.assert_true(public.credit_balance_units('$uid')=9995794);
select fixture.assert_true((select count(*) from public.credit_unit_ledger where user_id='$uid')=1);
select fixture.assert_true(public.reserve_usage('$uid',gen_random_uuid(),'note_import',1,0,0)->>'allowed'='false');
SQL
  fi
  printf 'PASS metered_%s_concurrent\n' "$scenario"
done

# Six independent sessions race for five grants without any paid balance.
fixture_stage=question_six_simultaneous
uid=$(sql -c 'select gen_random_uuid();')
sql -c "insert into auth.users(id,email) values ('$uid','$uid@example.test'); delete from public.welcome_question_grants where user_id='$uid';" >"$scratch/setup.out" 2>"$scratch/setup.err"
gate=830006
cat >"$scratch/controller.sql" <<SQL
set application_name = 'kairo_gate_questions_6';
select pg_advisory_lock($gate);
do \$barrier\$
declare arrived integer; attempt integer;
begin
  for attempt in 1..500 loop
    select count(*) into arrived from pg_catalog.pg_stat_activity
      where datname = current_database() and application_name like 'kairo_worker_questions_6_%'
        and wait_event_type = 'Lock' and wait_event = 'advisory';
    if arrived = 6 then
      perform pg_advisory_unlock($gate);
      return;
    end if;
    perform pg_sleep(0.01);
    perform pg_stat_clear_snapshot();
  end loop;
  raise exception 'Six question workers did not reach the barrier';
end;
\$barrier\$;
SQL
sql -f "$scratch/controller.sql" >"$scratch/controller.out" 2>"$scratch/controller.err" &
controller=$!
ready=0
attempt=0
while [ "$attempt" -lt 50 ]; do
  ready=$(sql -c "select count(*) from pg_catalog.pg_locks l join pg_catalog.pg_stat_activity a on a.pid=l.pid where a.datname=current_database() and a.application_name='kairo_gate_questions_6' and l.locktype='advisory' and l.mode='ExclusiveLock' and l.granted;")
  if [ "$ready" = 1 ]; then break; fi
  attempt=$((attempt + 1))
  sleep 0.01
done
if [ "$ready" != 1 ]; then printf '%s\n' 'FAIL: six-worker controller did not acquire barrier' >&2; exit 1; fi
batch_workers=
worker=1
while [ "$worker" -le 6 ]; do
  cat >"$scratch/batch_$worker.sql" <<SQL
set application_name = 'kairo_worker_questions_6_$worker';
begin;
set local role service_role;
select pg_advisory_xact_lock_shared($gate);
select public.reserve_metered_question('$uid', gen_random_uuid(), 1200000);
commit;
SQL
  sql -f "$scratch/batch_$worker.sql" >"$scratch/batch_$worker.out" 2>"$scratch/batch_$worker.err" &
  batch_workers="$batch_workers $!"
  worker=$((worker + 1))
done
failed=0
wait "$controller" || failed=1
controller=
for child in $batch_workers; do wait "$child" || failed=1; done
batch_workers=
if [ "$failed" != 0 ]; then
  printf '%s\n' 'FAIL: six-worker question race failed' >&2
  cat "$scratch/controller.err" "$scratch"/batch_*.err >&2
  exit 1
fi
sql <<SQL >"$scratch/assert.out" 2>"$scratch/assert.err"
select fixture.assert_true((select count(*) from public.credit_reservations where user_id='$uid')=5);
select fixture.assert_true((select count(*) from public.credit_reservations where user_id='$uid' and source='question_free')=5);
select fixture.assert_true(public.get_credit_state('$uid', 200)->>'freeQuestionsRemaining'='0');
select fixture.assert_true(public.get_balance('$uid')=0);
SQL
printf '%s\n' 'PASS question_six_simultaneous 1/1'
