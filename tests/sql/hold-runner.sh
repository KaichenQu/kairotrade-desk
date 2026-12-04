#!/bin/sh
# Execute the production SQL generator with hostile string defaults in the fixture DB.
set -eu
psql -X -q -v ON_ERROR_STOP=1 <<'SQL'
insert into auth.users(id,email) values ('abababab-abab-4bab-8bab-abababababab','runner@example.test');
insert into public.credit_ledger(user_id,delta,reason) values ('abababab-abab-4bab-8bab-abababababab',1,'fixture');
insert into public.credit_reservations(id,user_id,kind,source,quota_day,maximum_pips,maximum_units,state,updated_at)
  values ('abababab-abab-4bab-8bab-abababababab','abababab-abab-4bab-8bab-abababababab',
    'metered_question','paid',current_date,1,4206,'review',now()-interval '2 days');
SQL
for phase in report settle retry; do
  action=$phase
  [ "$phase" != retry ] || action=settle
  {
    cat "/hold-runner/$action.sql"
    printf '\\o /scratch/hold-%s-setting.json\n' "$phase"
    printf '%s\n' "select to_jsonb(current_setting('standard_conforming_strings'));"
  } | PGOPTIONS='-c standard_conforming_strings=off' psql -X --no-password --quiet --tuples-only --no-align --set=ON_ERROR_STOP=1 > "/scratch/hold-$phase.json"
done
psql -X -q -v ON_ERROR_STOP=1 <<'SQL'
do $$
declare expected jsonb := pg_read_file('/hold-runner/expected.json')::jsonb;
  report jsonb := pg_read_file('/scratch/hold-report.json')::jsonb;
  settled jsonb := pg_read_file('/scratch/hold-settle.json')::jsonb;
begin
  perform fixture.assert_true(exists(select 1 from jsonb_array_elements(report) h where h->>'hold_id'=expected->>'HOLD_ID'));
  perform fixture.assert_true(settled->>'hold_id'=expected->>'HOLD_ID' and settled->>'note'=expected->>'HOLD_NOTE');
  perform fixture.assert_true(settled->'actor'->>'operator'=expected->>'HOLD_OPERATOR' and settled->'actor'->>'role'='service_role');
  perform fixture.assert_true((settled->>'charged_units')::bigint=4206);
  perform fixture.assert_true(settled=pg_read_file('/scratch/hold-retry.json')::jsonb);
  perform fixture.assert_true(public.credit_balance_units((expected->>'HOLD_ID')::uuid)=9995794);
  perform fixture.assert_true(pg_read_file('/scratch/hold-report-setting.json')::jsonb='"off"'::jsonb);
  perform fixture.assert_true(pg_read_file('/scratch/hold-settle-setting.json')::jsonb='"off"'::jsonb);
end;
$$;
SQL
echo 'PASS generated hold SQL: read-only report, service role, JSON, literal round-trip and transaction-local settings'
