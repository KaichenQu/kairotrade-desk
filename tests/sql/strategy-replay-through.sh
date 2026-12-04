#!/usr/bin/env bash
# Disposable, offline strategy migration regression; never accepts a database URL.
set -euo pipefail
kairo_root=$(CDPATH= cd -- "$(dirname -- "$0")/../.." && pwd)
container_name="kairo-strategy-replay-$$"
cleanup() { docker rm --force "$container_name" >/dev/null 2>&1 || true; }
trap cleanup EXIT
timeout --kill-after=10 120 docker run --rm --pull never --name "$container_name" \
 --network none --read-only --cap-drop ALL --security-opt no-new-privileges \
 --cpus 2 --memory 1024m --pids-limit 128 \
 --ulimit nofile=256:256 --ulimit fsize=67108864:67108864 --user 65534:65534 \
 --tmpfs /scratch:rw,exec,nosuid,nodev,size=640m,mode=1777 \
 --mount "type=bind,src=$kairo_root/supabase/migrations,dst=/migrations,readonly" \
 --mount "type=bind,src=$kairo_root/supabase/rollbacks,dst=/rollbacks,readonly" \
 --mount "type=bind,src=$kairo_root/tests/sql,dst=/fixtures,readonly" \
 --workdir /scratch --entrypoint /usr/bin/env postgres:16 -i \
 PATH=/usr/lib/postgresql/16/bin:/usr/bin:/bin HOME=/scratch/home TMPDIR=/scratch/tmp \
 PGHOST=/scratch/tmp PGUSER=fixture_admin PGDATABASE=kairo_strategy_fixture \
 /bin/sh -ec '
  mkdir -p /scratch/home /scratch/tmp
  initdb -D /scratch/pg -U fixture_admin --auth=trust > /scratch/init.log 2>&1
  pg_ctl -D /scratch/pg -l /scratch/postgres.log -o "-c listen_addresses= -k /scratch/tmp -c fsync=off -c max_connections=20" -w start
  trap "pg_ctl -D /scratch/pg -m immediate -w stop >/dev/null" EXIT
  createdb kairo_strategy_fixture
  psql -X -v ON_ERROR_STOP=1 -f /fixtures/strategies.sql
 '
