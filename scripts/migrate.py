#!/usr/bin/env python3
"""Apply an explicit pending migration range without exposing connection credentials."""
import argparse
import os
from pathlib import Path
import re
import subprocess
import sys
from postgres_connection import POSTGRES_CLIENT_IMAGE, connection_env

MOUNT = '/migrations'


def migration_script(root, first, last=None):
    if not re.fullmatch(r"/[A-Za-z0-9_./-]+", str(root.resolve())):
        raise ValueError('Unsupported migration path')
    files = sorted(root.glob('[0-9][0-9][0-9]_*.sql'))
    versions = {int(path.name[:3]): path for path in files}
    last = max(versions) if last is None else last
    if first < 1 or first > last or any(v not in versions for v in range(first, last + 1)):
        raise ValueError('Migration range is invalid or has gaps')
    sql = ["\\set ON_ERROR_STOP on", "select pg_advisory_lock(6382174001);"]
    for version in range(first, last + 1):
        # Dynamic SQL permits the pre-ledger bootstrap; reject replay before any file runs.
        sql.append(f"""do $$ declare applied boolean; begin
 if to_regclass('public.schema_migrations') is not null then
  execute 'select exists(select 1 from public.schema_migrations where version = $1)' into applied using {version};
  if applied then raise exception 'Migration {version:03d} is already applied'; end if;
 end if;
end; $$;""")
    for version in range(first, last + 1):
        sql.append(f"\\ir {MOUNT}/{versions[version].name}")
        if version >= 14:
            sql.append(f"do $$ begin if not exists(select 1 from public.schema_migrations where version={version}) then raise exception 'Migration did not record its ledger version'; end if; end; $$;")
    sql.append('select pg_advisory_unlock(6382174001);')
    return '\n'.join(sql) + '\n'


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--from-version', type=int, default=14)
    parser.add_argument('--to-version', type=int)
    args = parser.parse_args()
    try:
        connection = connection_env(os.environ.get('SUPABASE_DB_URL', ''))
        root = Path(__file__).resolve().parents[1] / 'supabase/migrations'
        script = migration_script(root, args.from_version, args.to_version)
        env = {key: value for key, value in os.environ.items() if not key.startswith('PG') and key != 'SUPABASE_DB_URL'}
        env.update(connection)
        env['PGOPTIONS'] = (env.get('PGOPTIONS', '') + ' -c lock_timeout=3000 -c statement_timeout=120000').strip()
        command = ['docker', 'run', '--rm', '--interactive', '--volume', f'{root.resolve()}:{MOUNT}:ro']
        for key in dict.fromkeys((*connection, 'PGOPTIONS')): command.extend(['--env', key])
        command.extend([POSTGRES_CLIENT_IMAGE, 'psql', '-X', '--no-password', '-v', 'ON_ERROR_STOP=1'])
        result = subprocess.run(command, input=script, text=True, capture_output=True, env=env, timeout=600)
        if result.returncode:
            print('Migration failed; inspect the database ledger before retrying. Connection details and SQL errors are withheld.', file=sys.stderr)
            return 1
        print('Requested migrations applied and ledger entries verified.')
        return 0
    except (ValueError, OSError, subprocess.TimeoutExpired):
        print('Migration input or execution failed; connection details are withheld.', file=sys.stderr)
        return 1


if __name__ == '__main__':
    sys.exit(main())
