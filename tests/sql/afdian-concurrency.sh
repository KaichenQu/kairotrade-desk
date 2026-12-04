#!/bin/sh
set -eu
scratch=$(mktemp -d "${TMPDIR:-/tmp}/afdian-race.XXXXXX")
trap 'rm -rf "$scratch"' EXIT
sql() { psql -X -qAt -v ON_ERROR_STOP=1 "$@"; }
uid=$(sql -c 'select gen_random_uuid()')
sql <<SQL > /dev/null
insert into auth.users(id,email,email_confirmed_at) values ('$uid','$uid@example.test',now());
select public.record_afdian_order('race-order','plan','10.00','',false,'kits_10',array[]::text[],repeat('aa',32));
SQL
cat > "$scratch/controller.sql" <<'SQL'
begin;
select 1 from public.afdian_orders where out_trade_no='race-order' for update;
\! touch "$AFDIAN_RACE_READY"
do $$ declare i int; begin
  for i in 1..500 loop
    perform pg_stat_clear_snapshot();
    if (select count(*) from pg_stat_activity where application_name in ('afdian_a','afdian_b') and wait_event_type='Lock')=2 then return; end if;
    perform pg_sleep(0.01);
  end loop;
  raise exception 'Afdian workers did not reach the barrier';
end $$;
commit;
SQL
export AFDIAN_RACE_READY="$scratch/ready"
sql -f "$scratch/controller.sql" > "$scratch/controller.out" 2> "$scratch/controller.err" & controller=$!
i=0
while [ ! -f "$scratch/ready" ]; do i=$((i+1)); [ "$i" -lt 100 ] || exit 1; sleep 0.01; done
PGAPPNAME=afdian_a sql -c "set role service_role; select public.record_afdian_order('race-order','plan','10.00','$uid@example.test',true,'kits_10',array['$uid@example.test'],repeat('bb',32));" > "$scratch/a.out" 2> "$scratch/a.err" & a=$!
PGAPPNAME=afdian_b sql -c "set role service_role; select public.record_afdian_order('race-order','plan','10.00','$uid@example.test',true,'kits_10',array['$uid@example.test'],repeat('cc',32));" > "$scratch/b.out" 2> "$scratch/b.err" & b=$!
wait "$controller" || { cat "$scratch/controller.err"; exit 1; }
wait "$a" || { cat "$scratch/a.err"; exit 1; }
wait "$b" || { cat "$scratch/b.err"; exit 1; }
sql -c "select fixture.assert_true((select count(*) from public.redemption_codes where created_from='race-order')=1);select fixture.assert_true(public.credit_balance_units('$uid')=1000000000);" > /dev/null
echo 'PASS concurrent Afdian delivery: one code and one ledger grant'
