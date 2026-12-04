#!/bin/sh
# Migration 010 retains its historical 10-question limit; metered-concurrency.sh tests 016.
# Disposable PostgreSQL 16 fixture only. The parent supplies a private Unix
# socket and runs this read-only script in an offline, resource-bounded sandbox.
set -eu
umask 077

DB=kairo_atomic_fixture
SOCKET=${PGHOST:?PGHOST must name the disposable Unix socket directory}
case "$SOCKET" in /*) ;; *) printf '%s\n' 'FAIL: Unix socket path required' >&2; exit 1 ;; esac
case "$SOCKET" in *,*) printf '%s\n' 'FAIL: multiple hosts are forbidden' >&2; exit 1 ;; esac
PORT=${PGPORT:-5432}
case "$PORT" in ''|*[!0-9]*|??????*) printf '%s\n' 'FAIL: invalid fixture port' >&2; exit 1 ;; esac
if [ "$PORT" -lt 1 ] || [ "$PORT" -gt 65535 ]; then exit 1; fi
fixture_user=${PGUSER:-postgres}
unset PGHOSTADDR PGSERVICE PGPASSWORD
PGSERVICEFILE=/dev/null
PGCONNECT_TIMEOUT=3
PGOPTIONS='-c statement_timeout=10000 -c lock_timeout=3000 -c idle_in_transaction_session_timeout=10000'
export PGSERVICEFILE PGCONNECT_TIMEOUT PGOPTIONS

scratch=$(mktemp -d "${TMPDIR:-.}/atomic-concurrency.XXXXXX")
PGPASSFILE=$scratch/pgpass
: >"$PGPASSFILE"
chmod 600 "$PGPASSFILE"
export PGPASSFILE
controller=
worker_a=
worker_b=
batch_workers=
fixture_stage=preflight
cleanup() {
  fixture_status=$?
  for child in "$controller" "$worker_a" "$worker_b" $batch_workers; do
    if [ -n "$child" ]; then kill "$child" 2>/dev/null || :; wait "$child" 2>/dev/null || :; fi
  done
  if [ "$fixture_status" != 0 ]; then
    printf 'FAIL %s\n' "$fixture_stage" >&2
    for diagnostic in "$scratch"/*.err; do
      if [ -s "$diagnostic" ]; then cat "$diagnostic" >&2; fi
    done
  fi
  rm -rf "$scratch"
  return "$fixture_status"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM

sql() { psql -X -qAt -v ON_ERROR_STOP=1 -h "$SOCKET" -p "$PORT" -U "$fixture_user" -d "$DB" "$@"; }

# Refuse a normal database, a missing bootstrap, or a different server version.
sql <<'SQL' >"$scratch/preflight.out" 2>"$scratch/preflight.err"
select fixture.assert_true(current_database() = 'kairo_atomic_fixture');
select fixture.assert_true(current_setting('server_version_num')::integer between 160000 and 169999);
select fixture.assert_true(exists(select 1 from auth.users where email = 'alice@example.test'));
select fixture.assert_true(exists(select 1 from auth.users where email = 'bob@example.test'));
SQL

# An exclusive advisory lock is the barrier. Both independent worker sessions
# must be visibly blocked on its shared counterpart before the controller
# releases them. No timing-only delay is used to assume the workers arrived.
run_pair() {
  gate=$1
  action_a=$2
  action_b=$3
  controller_name=kairo_gate_$gate
  worker_prefix=kairo_worker_$gate
  cat >"$scratch/controller.sql" <<SQL
set application_name = '$controller_name';
select pg_advisory_lock($gate);
do \$barrier\$
declare arrived integer; attempt integer;
begin
  for attempt in 1..500 loop
    select count(*) into arrived from pg_catalog.pg_stat_activity
      where datname = current_database() and application_name in ('${worker_prefix}_a', '${worker_prefix}_b')
        and wait_event_type = 'Lock' and wait_event = 'advisory';
    if arrived = 2 then
      perform pg_advisory_unlock($gate);
      return;
    end if;
    perform pg_sleep(0.01);
    perform pg_stat_clear_snapshot();
  end loop;
  raise exception 'Fixture workers did not arrive at the barrier';
end;
\$barrier\$;
SQL
  sql -f "$scratch/controller.sql" >"$scratch/controller.out" 2>"$scratch/controller.err" &
  controller=$!
  # Confirm the controller acquired its exclusive lock before starting either
  # worker. Each poll is bounded by the fixture connection/statement timeouts.
  ready=0
  attempt=0
  while [ "$attempt" -lt 50 ]; do
    ready=$(sql -c "select count(*) from pg_catalog.pg_locks l join pg_catalog.pg_stat_activity a on a.pid=l.pid where a.datname=current_database() and a.application_name='$controller_name' and l.locktype='advisory' and l.mode='ExclusiveLock' and l.granted;")
    if [ "$ready" = 1 ]; then break; fi
    attempt=$((attempt + 1))
    sleep 0.01
  done
  if [ "$ready" != 1 ]; then printf '%s\n' 'FAIL: fixture controller did not acquire barrier' >&2; exit 1; fi
  cat >"$scratch/a.sql" <<SQL
set application_name = '${worker_prefix}_a';
begin;
set local role service_role;
select pg_advisory_xact_lock_shared($gate);
$action_a;
commit;
SQL
  cat >"$scratch/b.sql" <<SQL
set application_name = '${worker_prefix}_b';
begin;
set local role service_role;
select pg_advisory_xact_lock_shared($gate);
$action_b;
commit;
SQL
  sql -f "$scratch/a.sql" >"$scratch/a.out" 2>"$scratch/a.err" &
  worker_a=$!
  sql -f "$scratch/b.sql" >"$scratch/b.out" 2>"$scratch/b.err" &
  worker_b=$!
  failed=0
  wait "$controller" || failed=1
  controller=
  wait "$worker_a" || failed=1
  worker_a=
  wait "$worker_b" || failed=1
  worker_b=
  if [ "$failed" != 0 ]; then
    printf '%s\n' 'FAIL: concurrent fixture session failed' >&2
    cat "$scratch/controller.err" "$scratch/a.err" "$scratch/b.err" >&2
    exit 1
  fi
}

scenario=0
for case_name in quota_zero quota_paid paid_balance import_grant duplicate_event duplicate_session; do
  scenario=$((scenario + 1))
  trial=1
  while [ "$trial" -le 20 ]; do
    fixture_stage=${case_name}_$trial
    uid=$(sql -c 'select gen_random_uuid();')
    balance=0
    used=197
    imports=0
    expected=1
    free=1
    paid=0
    usage_kind=fixed
    maximum=3
    actual=3
    case "$case_name" in
      quota_paid) balance=3; expected=2; paid=1 ;;
      paid_balance) balance=3; used=200; free=0; paid=1 ;;
      import_grant) used=0; imports=1; usage_kind=note_import; maximum=10; actual=7 ;;
      duplicate_event|duplicate_session) used=0 ;;
    esac
    sql <<SQL >"$scratch/setup.out" 2>"$scratch/setup.err"
insert into auth.users(id,email) values ('$uid', '$uid@example.test');
delete from public.welcome_question_grants where user_id='$uid';
insert into public.credit_ledger(user_id,delta,reason) select '$uid', $balance, 'fixture' where $balance > 0;
insert into public.daily_usage(user_id,day,deepseek_pips_used) values ('$uid', (clock_timestamp() at time zone 'America/Los_Angeles')::date, $used);
insert into public.user_settings(user_id,ai_import_count) values ('$uid',$imports);
SQL
    gate=$((810000 + scenario * 100 + trial))
    case "$case_name" in
      duplicate_event|duplicate_session)
        event_a=evt_atomic_$uid
        event_b=$event_a
        if [ "$case_name" = duplicate_session ]; then event_b=evt_redelivery_$uid; fi
        run_pair "$gate" \
          "select public.apply_stripe_payment('$uid', '$event_a', 'cs_atomic_$uid', 'pack_300', 3000, 'cny', 300)" \
          "select public.apply_stripe_payment('$uid', '$event_b', 'cs_atomic_$uid', 'pack_300', 3000, 'cny', 300)"
        sql <<SQL >"$scratch/assert.out" 2>"$scratch/assert.err"
select fixture.assert_true((select count(*) from public.payment_receipts where user_id='$uid')=1);
select fixture.assert_true((select count(*) from public.credit_ledger where user_id='$uid' and reason='topup')=1);
select fixture.assert_true(public.get_balance('$uid')=300);
SQL
        ;;
      *)
        run_pair "$gate" \
          "select public.reserve_usage('$uid', gen_random_uuid(), '$usage_kind', $maximum, 200, 2)" \
          "select public.reserve_usage('$uid', gen_random_uuid(), '$usage_kind', $maximum, 200, 2)"
        sql <<SQL >"$scratch/assert.out" 2>"$scratch/assert.err"
select fixture.assert_true((select count(*) from public.credit_reservations where user_id='$uid')=$expected);
select fixture.assert_true((select count(*) from public.credit_reservations where user_id='$uid' and source in ('free','import_free'))=$free);
select fixture.assert_true((select count(*) from public.credit_reservations where user_id='$uid' and source='paid')=$paid);
SQL
        # The fixture owner enumerates IDs, then executes generated starts and
        # settlements as service_role without granting SELECT on private holds.
        sql -c "select format('select fixture.assert_true(public.start_usage(%L,%L)); select public.finish_usage(%L,%L,%L,%s);', '$uid',id,'$uid',id,'succeeded',$actual) from public.credit_reservations where user_id='$uid';" >"$scratch/settle.sql"
        {
          printf '%s\n' 'set role service_role;'
          cat "$scratch/settle.sql"
        } | sql >"$scratch/settle.out" 2>"$scratch/settle.err"
        sql <<SQL >"$scratch/final.out" 2>"$scratch/final.err"
select fixture.assert_true((select count(*) from public.credit_reservations where user_id='$uid' and state='settled')=$expected);
select fixture.assert_true((select count(*) from public.credit_ledger where user_id='$uid' and reason='usage:deepseek')=$paid);
select fixture.assert_true(public.get_balance('$uid')=$balance-3*$paid);
select fixture.assert_true(public.get_balance('$uid')>=0);
select fixture.assert_true((select deepseek_pips_used from public.daily_usage where user_id='$uid')=$used + case when '$usage_kind'='fixed' then $actual*$expected else 0 end);
select fixture.assert_true((select ai_import_count from public.user_settings where user_id='$uid')=$imports + case when '$usage_kind'='note_import' then 1 else 0 end);
SQL
        ;;
    esac
    trial=$((trial + 1))
  done
  printf 'PASS %s 20/20\n' "$case_name"
done

# Two workers at the last free question must serialize on the owner row.
# Once the grant is exhausted, the second may reserve only paid pips.
scenario=0
for case_name in question_last_free question_paid_fallback; do
  scenario=$((scenario + 1))
  trial=1
  while [ "$trial" -le 20 ]; do
    fixture_stage=${case_name}_$trial
    uid=$(sql -c 'select gen_random_uuid();')
    balance=0
    expected=1
    paid=0
    if [ "$case_name" = question_paid_fallback ]; then balance=3; expected=2; paid=1; fi
    sql <<SQL >"$scratch/setup.out" 2>"$scratch/setup.err"
insert into auth.users(id,email) values ('$uid', '$uid@example.test');
delete from public.welcome_question_grants where user_id='$uid';
insert into public.daily_usage(user_id,day,question_calls_used) values ('$uid', (clock_timestamp() at time zone 'UTC')::date, 9);
insert into public.credit_ledger(user_id,delta,reason) select '$uid', $balance, 'fixture' where $balance > 0;
SQL
    gate=$((820000 + scenario * 100 + trial))
    run_pair "$gate" \
      "select public.reserve_usage('$uid', gen_random_uuid(), 'question', 3, 200, 2)" \
      "select public.reserve_usage('$uid', gen_random_uuid(), 'question', 3, 200, 2)"
    sql <<SQL >"$scratch/assert.out" 2>"$scratch/assert.err"
select fixture.assert_true((select count(*) from public.credit_reservations where user_id='$uid')=$expected);
select fixture.assert_true((select count(*) from public.credit_reservations where user_id='$uid' and source='question_free')=1);
select fixture.assert_true((select count(*) from public.credit_reservations where user_id='$uid' and source='paid')=$paid);
select fixture.assert_true(public.get_credit_state('$uid', 200)->>'freeQuestionsRemaining'='0');
SQL
    sql -c "select format('select fixture.assert_true(public.start_usage(%L,%L)); select public.finish_usage(%L,%L,%L,%s);', '$uid',id,'$uid',id,'succeeded',3) from public.credit_reservations where user_id='$uid';" >"$scratch/settle.sql"
    {
      printf '%s\n' 'set role service_role;'
      cat "$scratch/settle.sql"
    } | sql >"$scratch/settle.out" 2>"$scratch/settle.err"
    sql <<SQL >"$scratch/final.out" 2>"$scratch/final.err"
select fixture.assert_true((select question_calls_used from public.daily_usage where user_id='$uid' and day=(clock_timestamp() at time zone 'UTC')::date)=10);
select fixture.assert_true(public.get_balance('$uid')=$balance-3*$paid);
select fixture.assert_true(public.get_balance('$uid')>=0);
SQL
    trial=$((trial + 1))
  done
  printf 'PASS %s 20/20\n' "$case_name"
done

# Eleven independent sessions race for ten grants without any paid balance.
fixture_stage=question_eleven_simultaneous
uid=$(sql -c 'select gen_random_uuid();')
sql -c "insert into auth.users(id,email) values ('$uid','$uid@example.test'); delete from public.welcome_question_grants where user_id='$uid';" >"$scratch/setup.out" 2>"$scratch/setup.err"
gate=830011
cat >"$scratch/controller.sql" <<SQL
set application_name = 'kairo_gate_questions_11';
select pg_advisory_lock($gate);
do \$barrier\$
declare arrived integer; attempt integer;
begin
  for attempt in 1..500 loop
    select count(*) into arrived from pg_catalog.pg_stat_activity
      where datname = current_database() and application_name like 'kairo_worker_questions_11_%'
        and wait_event_type = 'Lock' and wait_event = 'advisory';
    if arrived = 11 then
      perform pg_advisory_unlock($gate);
      return;
    end if;
    perform pg_sleep(0.01);
    perform pg_stat_clear_snapshot();
  end loop;
  raise exception 'Eleven question workers did not reach the barrier';
end;
\$barrier\$;
SQL
sql -f "$scratch/controller.sql" >"$scratch/controller.out" 2>"$scratch/controller.err" &
controller=$!
ready=0
attempt=0
while [ "$attempt" -lt 50 ]; do
  ready=$(sql -c "select count(*) from pg_catalog.pg_locks l join pg_catalog.pg_stat_activity a on a.pid=l.pid where a.datname=current_database() and a.application_name='kairo_gate_questions_11' and l.locktype='advisory' and l.mode='ExclusiveLock' and l.granted;")
  if [ "$ready" = 1 ]; then break; fi
  attempt=$((attempt + 1))
  sleep 0.01
done
if [ "$ready" != 1 ]; then printf '%s\n' 'FAIL: eleven-worker controller did not acquire barrier' >&2; exit 1; fi
batch_workers=
worker=1
while [ "$worker" -le 11 ]; do
  cat >"$scratch/batch_$worker.sql" <<SQL
set application_name = 'kairo_worker_questions_11_$worker';
begin;
set local role service_role;
select pg_advisory_xact_lock_shared($gate);
select public.reserve_usage('$uid', gen_random_uuid(), 'question', 3, 200, 2);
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
  printf '%s\n' 'FAIL: eleven-worker question race failed' >&2
  cat "$scratch/controller.err" "$scratch"/batch_*.err >&2
  exit 1
fi
sql <<SQL >"$scratch/assert.out" 2>"$scratch/assert.err"
select fixture.assert_true((select count(*) from public.credit_reservations where user_id='$uid')=10);
select fixture.assert_true((select count(*) from public.credit_reservations where user_id='$uid' and source='question_free')=10);
select fixture.assert_true(public.get_credit_state('$uid', 200)->>'freeQuestionsRemaining'='0');
select fixture.assert_true(public.get_balance('$uid')=0);
SQL
printf '%s\n' 'PASS question_eleven_simultaneous 1/1'

# After one hundred successful gift settlements, the next request is denied.
# Race the final gift slot to prove active holds count across sessions.
scenario=0
while [ "$scenario" -lt 20 ]; do
  scenario=$((scenario + 1))
  fixture_stage=welcome_last_$scenario
  uid=$(sql -c 'select gen_random_uuid();')
  sql <<SQL >"$scratch/setup.out" 2>"$scratch/setup.err"
insert into auth.users(id,email) values ('$uid','$uid@example.test');
update public.welcome_question_grants set questions_used=99 where user_id='$uid';
insert into public.daily_usage(user_id,day,question_calls_used)
  values ('$uid',(clock_timestamp() at time zone 'UTC')::date,10);
SQL
  run_pair "$((840000 + scenario))" \
    "select public.reserve_usage('$uid', gen_random_uuid(), 'question', 3, 200, 2)" \
    "select public.reserve_usage('$uid', gen_random_uuid(), 'question', 3, 200, 2)"
  sql <<SQL >"$scratch/assert.out" 2>"$scratch/assert.err"
select fixture.assert_true((select count(*) from public.credit_reservations where user_id='$uid')=1);
select fixture.assert_true((select count(*) from public.credit_reservations where user_id='$uid' and source='welcome_question')=1);
select fixture.assert_true(public.get_credit_state('$uid',200)->>'welcomeQuestionsRemaining'='0');
SQL
  sql -c "select format('select fixture.assert_true(public.start_usage(%L,%L)); select public.finish_usage(%L,%L,%L,%s);', '$uid',id,'$uid',id,'succeeded',3) from public.credit_reservations where user_id='$uid';" >"$scratch/settle.sql"
  {
    printf '%s\n' 'set role service_role;'
    cat "$scratch/settle.sql"
  } | sql >"$scratch/settle.out" 2>"$scratch/settle.err"
  sql <<SQL >"$scratch/final.out" 2>"$scratch/final.err"
select fixture.assert_true((select questions_used from public.welcome_question_grants where user_id='$uid')=100);
select fixture.assert_true(public.reserve_usage('$uid',gen_random_uuid(),'question',3,200,2)->>'allowed'='false');
SQL
done
printf '%s\n' 'PASS welcome_last_concurrent 20/20'

# A forced receipt failure must roll back the preceding ledger insertion in
# the same payment transaction, and a later legitimate retry must credit once.
uid=$(sql -c 'select gen_random_uuid();')
fixture_stage=receipt_rollback
sql <<SQL >"$scratch/rollback.out" 2>"$scratch/rollback.err"
insert into auth.users(id,email) values ('$uid','$uid@example.test');
create function fixture.reject_receipt() returns trigger language plpgsql as \$failure\$
begin
  if new.event_id='evt_atomic_rollback_$uid' then raise exception 'fixture receipt failure' using errcode='P0001'; end if;
  return new;
end;
\$failure\$;
create trigger fixture_reject_receipt before insert on public.payment_receipts for each row execute function fixture.reject_receipt();
set role service_role;
select fixture.assert_error(\$query\$select public.apply_stripe_payment('$uid','evt_atomic_rollback_$uid','cs_atomic_rollback_$uid','pack_300',3000,'cny',300)\$query\$,'P0001');
reset role;
select fixture.assert_true(not exists(select 1 from public.payment_receipts where user_id='$uid'));
select fixture.assert_true(not exists(select 1 from public.credit_ledger where user_id='$uid'));
drop trigger fixture_reject_receipt on public.payment_receipts;
drop function fixture.reject_receipt();
set role service_role;
select public.apply_stripe_payment('$uid','evt_atomic_rollback_$uid','cs_atomic_rollback_$uid','pack_300',3000,'cny',300);
select public.apply_stripe_payment('$uid','evt_atomic_rollback_$uid','cs_atomic_rollback_$uid','pack_300',3000,'cny',300);
reset role;
select fixture.assert_true(public.get_balance('$uid')=300);
select fixture.assert_true((select count(*) from public.credit_ledger where user_id='$uid')=1);
SQL
printf '%s\n' 'PASS receipt_rollback 1/1'

# The populated disposable database now proves that migration 008 refuses old
# top-ups before running any DDL. The exact preflight error is required: an
# unrelated "table exists" failure does not satisfy this assertion.
fixture_stage=migration_guard
if sql -f /migrations/008_atomic_usage.sql >"$scratch/guard.out" 2>"$scratch/guard.err"; then
  printf '%s\n' 'FAIL: migration accepted existing topups' >&2
  exit 1
fi
if ! grep -F 'Existing topups require verified event/session reconciliation before migration 008' "$scratch/guard.err" >/dev/null; then
  printf '%s\n' 'FAIL: migration did not stop at the historical-topup preflight' >&2
  exit 1
fi
sql <<SQL >"$scratch/guard-check.out" 2>"$scratch/guard-check.err"
select fixture.assert_true(public.get_balance('$uid')=300);
select fixture.assert_true((select count(*) from public.payment_receipts where user_id='$uid')=1);
SQL
printf '%s\n' 'PASS migration_guard 1/1' 'PASS mixed_paid_question_refund 1/1' 'PASS total 184/184'
