#!/bin/sh
set -eu
scratch=$(mktemp -d "${TMPDIR:-/tmp}/strong-race.XXXXXX")
trap 'rm -rf "$scratch"' EXIT
sql() { psql -X -qAt -v ON_ERROR_STOP=1 "$@"; }
uid=$(sql -c 'select gen_random_uuid()')
sql <<SQL > /dev/null
insert into auth.users(id,email) values ('$uid','$uid@example.test');
insert into public.entitlements(user_id,plan,expires_at) values ('$uid','max',now()+interval '30 days');
insert into public.daily_usage(user_id,day,plan_strong_used) values ('$uid',(clock_timestamp() at time zone 'UTC')::date,19);
select public.get_credit_state('$uid',200);
SQL
cat > "$scratch/controller.sql" <<SQL
begin;
select 1 from public.credit_accounts where user_id='$uid' for update;
\! touch "\$STRONG_RACE_READY"
do \$\$ declare i int; begin
  for i in 1..500 loop
    perform pg_stat_clear_snapshot();
    if (select count(*) from pg_stat_activity where application_name in ('strong_a','strong_b') and wait_event_type='Lock')=2 then return; end if;
    perform pg_sleep(0.01);
  end loop;
  raise exception 'Strong workers did not reach the barrier';
end \$\$;
commit;
SQL
export STRONG_RACE_READY="$scratch/ready"
sql -f "$scratch/controller.sql" > "$scratch/controller.out" 2> "$scratch/controller.err" & controller=$!
i=0
while [ ! -f "$scratch/ready" ]; do i=$((i+1)); [ "$i" -lt 100 ] || exit 1; sleep 0.01; done
PGAPPNAME=strong_a sql -c "set role service_role; select public.reserve_plan_strong('$uid');" > "$scratch/a.out" 2> "$scratch/a.err" & a=$!
PGAPPNAME=strong_b sql -c "set role service_role; select public.reserve_plan_strong('$uid');" > "$scratch/b.out" 2> "$scratch/b.err" & b=$!
wait "$controller" || { cat "$scratch/controller.err"; exit 1; }
wait "$a" || { cat "$scratch/a.err"; exit 1; }
wait "$b" || { cat "$scratch/b.err"; exit 1; }
[ "$(cat "$scratch/a.out" "$scratch/b.out" | grep -c '^0$')" = 1 ]
[ "$(cat "$scratch/a.out" "$scratch/b.out" | grep -c '^-1$')" = 1 ]
sql -c "select fixture.assert_true((select plan_strong_used from public.daily_usage where user_id='$uid')=20); select fixture.assert_true((select count(*) from public.credit_reservations where user_id='$uid')=1);" > /dev/null
echo 'PASS concurrent Strong reservation: exactly one final daily slot'
