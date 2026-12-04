#!/usr/bin/env bash
# Disposable, offline accounting regression; never accepts a database URL.
set -euo pipefail
kairo_root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
container_name="kairo-accounting-$$"
kairo_hold_scripts=$(mktemp -d "${TMPDIR:-/tmp}/kairo-hold-sql.XXXXXXXX")
cleanup() {
  docker rm --force "$container_name" >/dev/null 2>&1 || true
  rm -rf "$kairo_hold_scripts"
}
trap cleanup EXIT
python3 - "$kairo_root/scripts" "$kairo_hold_scripts" <<'PY'
import json, sys
from pathlib import Path
sys.path.insert(0, sys.argv[1])
from holds import hold_script
root = Path(sys.argv[2])
values = {'HOLD_ID': 'abababab-abab-4bab-8bab-abababababab', 'HOLD_OUTCOME': 'charged',
          'HOLD_NOTE': r"Provider\'s evidence; SELECT 1;", 'HOLD_OPERATOR': r"fixture\'s operator"}
(root / 'expected.json').write_text(json.dumps(values))
for action in ('report', 'settle'):
    (root / f'{action}.sql').write_text(hold_script(action, values if action == 'settle' else {}))
PY
chmod 755 "$kairo_hold_scripts"
chmod 644 "$kairo_hold_scripts/expected.json" "$kairo_hold_scripts/report.sql" "$kairo_hold_scripts/settle.sql"
timeout --kill-after=10 240 docker run --rm --pull never --name "$container_name" \
  --network none --read-only --cap-drop ALL --security-opt no-new-privileges \
  --cpus 2 --memory 1024m --pids-limit 128 \
  --ulimit nofile=256:256 --ulimit fsize=67108864:67108864 --user 65534:65534 \
  --tmpfs /scratch:rw,exec,nosuid,nodev,size=640m,mode=1777 \
  --mount "type=bind,src=$kairo_root/supabase/migrations,dst=/migrations,readonly" \
  --mount "type=bind,src=$kairo_root/tests/sql,dst=/fixtures,readonly" \
  --mount "type=bind,src=$kairo_root/supabase/rollbacks,dst=/rollbacks,readonly" \
  --mount "type=bind,src=$kairo_hold_scripts,dst=/hold-runner,readonly" \
  --workdir /scratch --entrypoint /usr/bin/env postgres:16@sha256:ce81150802644ddfac1db4da9e63be6f2a3818aa6ee98a7a28838aeea65dc37a -i \
  PATH=/usr/lib/postgresql/16/bin:/usr/bin:/bin HOME=/scratch/home TMPDIR=/scratch/tmp \
  PGHOST=/scratch/tmp PGUSER=fixture_admin PGDATABASE=kairo_atomic_fixture \
  /bin/sh -ec '
    mkdir -p /scratch/home /scratch/tmp
    initdb -D /scratch/pg -U fixture_admin --auth=trust > /scratch/init.log 2>&1
    pg_ctl -D /scratch/pg -l /scratch/postgres.log -o "-c listen_addresses= -k /scratch/tmp -c fsync=off -c max_connections=20" -w start
    trap "pg_ctl -D /scratch/pg -m immediate -w stop >/dev/null" EXIT
    createdb kairo_permission_fixture
    PGDATABASE=kairo_permission_fixture psql -X -v ON_ERROR_STOP=1 -f /fixtures/permission-boundaries.sql
    dropdb kairo_permission_fixture
    psql -X -d postgres -v ON_ERROR_STOP=1 -c "drop role anon, authenticated, service_role"
    createdb kairo_atomic_fixture
    psql -X -v ON_ERROR_STOP=1 -f /fixtures/atomic-usage.sql
    sh /fixtures/atomic-concurrency.sh
    if psql -X -v ON_ERROR_STOP=1 -f /migrations/011_metered_flash.sql > /scratch/metered-guard.out 2> /scratch/metered-guard.err; then
      echo "Metered migration accepted active reservations" >&2
      exit 1
    fi
    grep -F "Active credit reservations require reconciliation before metered cutover" /scratch/metered-guard.err >/dev/null
    if psql -X -v ON_ERROR_STOP=1 -f /migrations/014_schema_version.sql > /scratch/schema-guard.out 2> /scratch/schema-guard.err; then
      echo "Schema version accepted missing prerequisite migrations" >&2
      exit 1
    fi
    grep -F "Apply migrations 001 through 013" /scratch/schema-guard.err >/dev/null
    psql -X -v ON_ERROR_STOP=1 -f /fixtures/atomic-metered.sql
    sh /fixtures/metered-concurrency.sh
    psql -X -v ON_ERROR_STOP=1 -f /fixtures/hold-reconciliation.sql
    sh /fixtures/hold-concurrency.sh
    sh /fixtures/hold-runner.sh
    psql -X -v ON_ERROR_STOP=1 -f /fixtures/plans-and-codes.sql
    sh /fixtures/redemption-concurrency.sh
    psql -X -v ON_ERROR_STOP=1 -f /fixtures/plan-review-fixes.sql
    psql -X -v ON_ERROR_STOP=1 -f /fixtures/plan-strong.sql
    sh /fixtures/plan-strong-concurrency.sh
    psql -X -v ON_ERROR_STOP=1 -f /fixtures/afdian-orders.sql
    sh /fixtures/afdian-concurrency.sh
    if [ -f /migrations/021_scan.sql ]; then
      psql -X -v ON_ERROR_STOP=1 -f /migrations/019_free_daily_exhausted.sql
      psql -X -v ON_ERROR_STOP=1 -f /migrations/020_table_grants.sql
      psql -X -v ON_ERROR_STOP=1 -f /migrations/021_scan.sql
      psql -X -v ON_ERROR_STOP=1 -f /migrations/022_plan_limits.sql
      createdb kairo_strategy_fixture
      PGDATABASE=kairo_strategy_fixture psql -X -v ON_ERROR_STOP=1 -f /fixtures/strategies.sql
      dropdb kairo_strategy_fixture
      if psql -X -v ON_ERROR_STOP=1 -f /rollbacks/023_strategies.sql > /scratch/strategy-rollback-guard.out 2> /scratch/strategy-rollback-guard.err; then
        echo "Strategy rollback accepted schema version 022" >&2
        exit 1
      fi
      grep -F "Rollback requires schema version 023" /scratch/strategy-rollback-guard.err >/dev/null
      psql -X -v ON_ERROR_STOP=1 -f /migrations/023_strategies.sql
      psql -X -v ON_ERROR_STOP=1 -f /rollbacks/023_strategies.sql
      psql -X -v ON_ERROR_STOP=1 -f /fixtures/strategies-rollback.sql
      psql -X -v ON_ERROR_STOP=1 -f /rollbacks/022_plan_limits.sql
      psql -X -v ON_ERROR_STOP=1 -f /fixtures/plan-limits-rollback.sql
      psql -X -v ON_ERROR_STOP=1 -f /migrations/022_plan_limits.sql
      psql -X -v ON_ERROR_STOP=1 -f /fixtures/plan-limits.sql
      if psql -X -v ON_ERROR_STOP=1 -f /rollbacks/022_plan_limits.sql > /scratch/plan-rollback.out 2> /scratch/plan-rollback.err; then
        echo "Plan rollback discarded usage above 30" >&2
        exit 1
      fi
      grep -F "Reconcile plan usage above 30 before rollback" /scratch/plan-rollback.err >/dev/null
      echo "PASS plan rollback preserves usage above 30 and refuses unsafe constraint shrink"
      createdb kairo_watch_positions_fixture
      if PGDATABASE=kairo_watch_positions_fixture psql -X -v ON_ERROR_STOP=1 -c "create table public.schema_migrations(version integer primary key)" -f /migrations/027_drop_watch_positions.sql > /scratch/watch-drop-guard.out 2> /scratch/watch-drop-guard.err; then
        echo "Watch positions drop ran without migration 025" >&2
        exit 1
      fi
      grep -F "Apply migration 025 first" /scratch/watch-drop-guard.err >/dev/null
      PGDATABASE=kairo_watch_positions_fixture psql -X -v ON_ERROR_STOP=1 -c "drop table public.schema_migrations"
      PGDATABASE=kairo_watch_positions_fixture psql -X -v ON_ERROR_STOP=1 -f /fixtures/watch-positions-drop.sql
      if PGDATABASE=kairo_watch_positions_fixture psql -X -v ON_ERROR_STOP=1 -f /rollbacks/027_drop_watch_positions.sql > /scratch/watch-rollback-guard.out 2> /scratch/watch-rollback-guard.err; then
        echo "Watch positions drop rollback ran without migration 027" >&2
        exit 1
      fi
      grep -F "Rollback requires migration 027" /scratch/watch-rollback-guard.err >/dev/null
      PGDATABASE=kairo_watch_positions_fixture psql -X -v ON_ERROR_STOP=1 -f /migrations/027_drop_watch_positions.sql
      if PGDATABASE=kairo_watch_positions_fixture psql -X -v ON_ERROR_STOP=1 -f /rollbacks/025_watch_positions.sql > /scratch/watch-order-guard.out 2> /scratch/watch-order-guard.err; then
        echo "Watch positions rollback ran with migration 027 installed" >&2
        exit 1
      fi
      grep -F "Roll back 027 first" /scratch/watch-order-guard.err >/dev/null
      dropdb kairo_watch_positions_fixture
      createdb kairo_watch_picks_fixture
      PGDATABASE=kairo_watch_picks_fixture psql -X -v ON_ERROR_STOP=1 -f /fixtures/watch-picks.sql
      if PGDATABASE=kairo_watch_picks_fixture psql -X -v ON_ERROR_STOP=1 -f /rollbacks/026_watch_picks.sql > /scratch/watch-picks-rollback-guard.out 2> /scratch/watch-picks-rollback-guard.err; then
        echo "Watch picks rollback ran without migration 026" >&2
        exit 1
      fi
      grep -F "Rollback requires migration 026" /scratch/watch-picks-rollback-guard.err >/dev/null
      dropdb kairo_watch_picks_fixture
    fi
  '
