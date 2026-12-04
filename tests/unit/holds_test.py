"""Hold maintenance input, trust and credential contracts; no production database."""
import importlib.util
import io
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / 'scripts'))
SPEC = importlib.util.spec_from_file_location('holds', ROOT / 'scripts/holds.py')
HOLDS = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(HOLDS)
HOLD = 'aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa'
URL = 'postgresql://fixture:private%3Apassword@db.example:6543/postgres?sslmode=verify-full'


class HoldsTests(unittest.TestCase):
    def environment(self, **extra):
        values = dict(SUPABASE_DB_URL=URL, GITHUB_REF='refs/heads/main', GITHUB_EVENT_NAME='workflow_dispatch')
        values.update(extra)
        return values

    def settle(self, **extra):
        values = dict(HOLD_ID=HOLD, HOLD_OUTCOME='charged', HOLD_NOTE="Provider's evidence", HOLD_OPERATOR='owner run=123 attempt=1')
        values.update(extra)
        return values

    def test_report_is_read_only_with_a_positive_bounded_age(self):
        sql = HOLDS.hold_script('report', {})
        self.assertIn('begin read only;', sql)
        self.assertIn('set local role service_role;', sql)
        self.assertIn("interval '86400 seconds'", sql)
        self.assertNotIn('settle_hold', sql)
        for values in ({'HOLD_ID': HOLD}, {'HOLD_NOTE': 'evidence'}, {'HOLD_OUTCOME': 'charged'},
                       *({'HOLD_OLDER_THAN_SECONDS': age} for age in ('0', '-1', '31536001', "1'; delete", '1.5'))):
            with self.subTest(values=values), self.assertRaises(ValueError):
                HOLDS.hold_script('report', values)

    def test_settlement_requires_every_explicit_field_and_quotes_literals(self):
        sql = HOLDS.hold_script('settle', self.settle())
        self.assertIn("'Provider''s evidence'", sql)
        self.assertTrue(sql.startswith('begin;\nset local standard_conforming_strings = on;\n'))
        self.assertIn('set local role service_role;', sql)
        self.assertEqual(sql.count('public.settle_hold('), 1)
        self.assertNotIn('report_stuck_holds', sql)
        for values in (self.settle(HOLD_ID=''), self.settle(HOLD_ID='other'), self.settle(HOLD_OUTCOME='succeeded'),
                       self.settle(HOLD_NOTE=' '), self.settle(HOLD_NOTE='x' * 2001), self.settle(HOLD_NOTE='line\n\\gexec'),
                       self.settle(HOLD_OPERATOR=''), self.settle(HOLD_FAIL_IF_STUCK='true'), self.settle(HOLD_OLDER_THAN_SECONDS='86400')):
            with self.subTest(values=values), self.assertRaises(ValueError):
                HOLDS.hold_script('settle', values)
        with self.assertRaises(ValueError): HOLDS.hold_script('other', {})

    def test_string_policy_is_transaction_local_for_both_actions(self):
        for action, values, begin in [('report', {}, 'begin read only;'), ('settle', self.settle(HOLD_NOTE=r"Provider\'s evidence"), 'begin;')]:
            sql = HOLDS.hold_script(action, values)
            self.assertEqual(sql.splitlines()[:3], [begin, 'set local standard_conforming_strings = on;', 'set local role service_role;'])
            self.assertNotIn('set standard_conforming_strings', sql)
            if action == 'settle': self.assertIn(r"'Provider\''s evidence'", sql)

    def test_maintenance_refusals_happen_before_connection(self):
        for action, values in [('settle', self.environment(GITHUB_EVENT_NAME='schedule')),
                               ('report', self.environment()), ('settle', self.environment(**self.settle(HOLD_OUTCOME='other')))]:
            if action == 'report': values['GITHUB_REF'] = 'refs/heads/feature'
            with self.subTest(action=action), patch.dict(os.environ, values, clear=True), patch('sys.argv', ['holds.py', action]), patch.object(HOLDS.subprocess, 'run') as run, patch('sys.stderr', new_callable=io.StringIO):
                self.assertEqual(HOLDS.main(), 2)
                run.assert_not_called()

    def test_reports_count_and_scheduled_failures_do_not_settle(self):
        for event, count, fail, expected in [('workflow_dispatch', 1, 'false', 0), ('workflow_dispatch', 1, 'true', 1), ('schedule', 1, 'false', 1), ('schedule', 0, 'false', 0)]:
            rows = [{'hold_id': HOLD}] * count
            with self.subTest(event=event, count=count), patch.dict(os.environ, self.environment(GITHUB_EVENT_NAME=event, HOLD_FAIL_IF_STUCK=fail), clear=True), patch('sys.argv', ['holds.py', 'report']), patch.object(HOLDS.subprocess, 'run', return_value=SimpleNamespace(returncode=0, stdout=json.dumps(rows))) as run, patch('sys.stdout', new_callable=io.StringIO) as output, patch('sys.stderr', new_callable=io.StringIO):
                self.assertEqual(HOLDS.main(), expected)
                self.assertEqual(json.loads(output.getvalue()), {'count': count, 'holds': rows})
                self.assertNotIn(URL, str(run.call_args.args))
                self.assertNotIn('private:password', str(run.call_args.args))
                env = run.call_args.kwargs['env']
                self.assertEqual(env['PGDATABASE'], 'postgres')
                self.assertEqual(env['PGHOST'], 'db.example')
                self.assertEqual(env['PGPORT'], '6543')
                self.assertEqual(env['PGUSER'], 'fixture')
                self.assertEqual(env['PGPASSWORD'], 'private:password')
                self.assertEqual(env['PGSSLMODE'], 'verify-full')
                self.assertNotIn('SUPABASE_DB_URL', env)
                self.assertNotIn('settle_hold', run.call_args.kwargs['input'])

    def test_settlement_result_and_failure_do_not_expose_database_errors(self):
        for result, expected in [(SimpleNamespace(returncode=0, stdout=json.dumps({'hold_id': HOLD, 'outcome': 'charged'})), 0),
                                 (SimpleNamespace(returncode=1, stdout='', stderr=URL), 1),
                                 (SimpleNamespace(returncode=0, stdout='not json'), 1)]:
            with self.subTest(expected=expected), patch.dict(os.environ, self.environment(**self.settle()), clear=True), patch('sys.argv', ['holds.py', 'settle']), patch.object(HOLDS.subprocess, 'run', return_value=result), patch('sys.stdout', new_callable=io.StringIO) as output, patch('sys.stderr', new_callable=io.StringIO) as error:
                self.assertEqual(HOLDS.main(), expected)
                self.assertNotIn(URL, output.getvalue() + error.getvalue())

    def test_uncertain_settlement_is_not_automatically_retried(self):
        with patch.dict(os.environ, self.environment(**self.settle()), clear=True), patch('sys.argv', ['holds.py', 'settle']), patch.object(HOLDS.subprocess, 'run', side_effect=subprocess.TimeoutExpired('docker', 45)) as run, patch('sys.stderr', new_callable=io.StringIO) as error:
            self.assertEqual(HOLDS.main(), 1)
            self.assertEqual(run.call_count, 1)
            self.assertIn('Inspect the hold before retrying', error.getvalue())


if __name__ == '__main__':
    unittest.main()
