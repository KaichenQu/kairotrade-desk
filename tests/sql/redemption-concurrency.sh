#!/bin/sh
set -eu
scratch=$(mktemp -d "${TMPDIR:-/tmp}/redemption-race.XXXXXX")
trap 'rm -rf "$scratch"' EXIT
sql() { psql -X -qAt -v ON_ERROR_STOP=1 "$@"; }
uid=$(sql -c "select gen_random_uuid()")
sql -c "insert into auth.users(id,email) values ('$uid','$uid@example.test'); insert into public.redemption_codes(code_hash,kind,created_from) values (decode(repeat('ab',32),'hex'),'kits_10','race');" > /dev/null
# The controller holds the actual code row until both sessions are waiting on it.
cat > "$scratch/controller.sql" <<'SQL'
begin;
select 1 from public.redemption_codes where code_hash=decode(repeat('ab',32),'hex') for update;
\! touch "$REDEEM_RACE_READY"
do $$ declare i int; begin
  for i in 1..500 loop
    perform pg_stat_clear_snapshot();
    if (select count(*) from pg_stat_activity where application_name in ('redeem_a','redeem_b') and wait_event_type='Lock')=2 then return; end if;
    perform pg_sleep(0.01);
  end loop;
  raise exception 'Redemption workers did not reach the barrier';
end $$;
commit;
SQL
export REDEEM_RACE_READY="$scratch/ready"
sql -f "$scratch/controller.sql" > "$scratch/controller.out" 2> "$scratch/controller.err" & controller=$!
i=0
while [ ! -f "$scratch/ready" ]; do i=$((i+1)); [ "$i" -lt 100 ] || exit 1; sleep 0.01; done
# Different users avoid serializing on the account row instead of the code row.
other=$(sql -c "select gen_random_uuid()")
sql -c "insert into auth.users(id,email) values ('$other','$other@example.test')" > /dev/null
PGAPPNAME=redeem_a sql -c "set role service_role; select public.redeem_code('$uid',repeat('ab',32));" > "$scratch/a.out" 2> "$scratch/a.err" & a=$!
PGAPPNAME=redeem_b sql -c "set role service_role; select public.redeem_code('$other',repeat('ab',32));" > "$scratch/b.out" 2> "$scratch/b.err" & b=$!
wait "$controller" || { cat "$scratch/controller.err"; exit 1; }
wait "$a" || { cat "$scratch/a.err"; exit 1; }
wait "$b" || { cat "$scratch/b.err"; exit 1; }
[ "$(cat "$scratch/a.out" "$scratch/b.out" | grep -c '"ok": true')" = 1 ]
[ "$(cat "$scratch/a.out" "$scratch/b.out" | grep -c REDEEM_USED)" = 1 ]
sql -c "select fixture.assert_true((select sum(delta) from public.credit_ledger where user_id in ('$uid','$other'))=100)" > /dev/null
echo 'PASS concurrent redemption: one grant across two users'
