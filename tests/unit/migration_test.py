"""Migration runner contracts without database credentials or network."""
import importlib.util
import io
import os
import sys
from pathlib import Path
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).resolve().parents[2] / 'scripts'))
SPEC = importlib.util.spec_from_file_location('migrate', Path(__file__).resolve().parents[2] / 'scripts/migrate.py')
MIGRATE = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(MIGRATE)


class MigrationTests(unittest.TestCase):
    def test_range_is_ordered_and_replay_guard_precedes_every_file(self):
        with tempfile.TemporaryDirectory() as folder:
            root = Path(folder)
            for version in (14, 15): (root / f'{version:03d}_fixture.sql').touch()
            sql = MIGRATE.migration_script(root, 14)
            self.assertLess(sql.index('Migration 015'), sql.index('\\ir '))
            self.assertLess(sql.index('\\ir /migrations/014_fixture.sql'), sql.index('\\ir /migrations/015_fixture.sql'))
            self.assertNotIn(folder, sql)
            self.assertIn('pg_advisory_lock', sql)
            self.assertIn('already applied', sql)
            with self.assertRaises(ValueError): MIGRATE.migration_script(root, 13)

    def test_failure_output_never_contains_database_url(self):
        value = 'postgresql://fixture:private%3Apassword@db.example:6543/postgres?sslmode=verify-full'
        result = SimpleNamespace(returncode=1, stderr=value)
        with patch.dict(os.environ, {'SUPABASE_DB_URL': value}), patch('sys.argv', ['migrate.py']), patch.object(MIGRATE.subprocess, 'run', return_value=result) as run, patch('sys.stderr', new_callable=io.StringIO) as error:
            self.assertEqual(MIGRATE.main(), 1)
            self.assertNotIn(value, error.getvalue())
            self.assertNotIn(value, str(run.call_args.args))
            env = run.call_args.kwargs['env']
            self.assertEqual({key:env[key] for key in ('PGHOST','PGPORT','PGUSER','PGPASSWORD','PGDATABASE','PGSSLMODE')}, {'PGHOST':'db.example','PGPORT':'6543','PGUSER':'fixture','PGPASSWORD':'private:password','PGDATABASE':'postgres','PGSSLMODE':'verify-full'})
            self.assertNotIn('SUPABASE_DB_URL', env)
            self.assertIn('statement_timeout=120000', env['PGOPTIONS'])

    def test_psql_runs_in_container_with_secrets_only_in_env(self):
        value = 'postgresql://fixture:private%3Apassword@db.example:6543/postgres?sslmode=verify-full'
        result = SimpleNamespace(returncode=0)
        with patch.dict(os.environ, {'SUPABASE_DB_URL': value}), patch('sys.argv', ['migrate.py', '--from-version', '14', '--to-version', '14']), patch.object(MIGRATE.subprocess, 'run', return_value=result) as run, patch('sys.stdout', new_callable=io.StringIO):
            self.assertEqual(MIGRATE.main(), 0)
        command = run.call_args.args[0]
        self.assertEqual(command[:4], ['docker', 'run', '--rm', '--interactive'])
        self.assertEqual(command[command.index('--volume') + 1].rsplit(':', 2)[1:], ['/migrations', 'ro'])
        envs = [command[i + 1] for i, part in enumerate(command) if part == '--env']
        self.assertTrue({'PGHOST', 'PGPORT', 'PGUSER', 'PGPASSWORD', 'PGDATABASE', 'PGSSLMODE'} <= set(envs))
        self.assertEqual(envs.count('PGOPTIONS'), 1)
        self.assertEqual(command[-6:], ['postgres:18@sha256:64c8b0d31e4ab6ea665e8426ea406a94bf52de3c05b3a4a8bf713704eefa9328', 'psql', '-X', '--no-password', '-v', 'ON_ERROR_STOP=1'])
        self.assertIn('\\ir /migrations/014_', run.call_args.kwargs['input'])
        self.assertEqual(run.call_args.kwargs['timeout'], 600)
        for secret in (value, 'private:password', 'db.example'): self.assertNotIn(secret, ' '.join(command))
