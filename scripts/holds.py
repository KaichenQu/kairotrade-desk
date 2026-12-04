#!/usr/bin/env python3
"""Report unresolved credit holds or explicitly settle one, under service_role only."""
import argparse
import json
import os
import re
import subprocess
import sys
from uuid import UUID
from postgres_connection import POSTGRES_CLIENT_IMAGE, connection_env


def hold_script(action, values):
    fail = values.get('HOLD_FAIL_IF_STUCK', 'false')
    if fail not in ('true', 'false'):
        raise ValueError('Invalid report failure policy')
    prefix = 'begin' + (' read only' if action == 'report' else '')
    prefix += ";\nset local standard_conforming_strings = on;\nset local role service_role;\nset local statement_timeout = '30s';\nset local lock_timeout = '3s';\n"
    if action == 'report':
        if any(values.get(key) for key in ('HOLD_ID', 'HOLD_OUTCOME', 'HOLD_NOTE')):
            raise ValueError('Report does not accept settlement fields')
        age = values.get('HOLD_OLDER_THAN_SECONDS', '86400')
        if not re.fullmatch(r'[0-9]{1,8}', age) or not 1 <= int(age) <= 31536000:
            raise ValueError('Report age must be 1 through 31536000 seconds')
        return prefix + f"select coalesce(jsonb_agg(to_jsonb(h)), '[]'::jsonb) from public.report_stuck_holds(interval '{int(age)} seconds') h;\ncommit;\n"
    if action != 'settle' or fail == 'true' or values.get('HOLD_OLDER_THAN_SECONDS'):
        raise ValueError('Invalid settlement action or report fields')
    hold = str(UUID(values.get('HOLD_ID', '')))
    outcome, note, operator = (values.get(key, '') for key in ('HOLD_OUTCOME', 'HOLD_NOTE', 'HOLD_OPERATOR'))
    if outcome not in ('charged', 'released') or not note.strip() or len(note) > 2000 or not operator.strip() or len(operator) > 256:
        raise ValueError('Settlement requires a hold, charged/released outcome, note and operator')
    if any(ord(char) < 32 for char in note + operator):
        raise ValueError('Note and operator must be single-line text')
    literal = lambda value: "'" + value.replace("'", "''") + "'"
    return prefix + f"set local kairo.hold_operator = {literal(operator)};\nselect public.settle_hold({literal(hold)}::uuid, {literal(outcome)}, {literal(note)});\ncommit;\n"


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('action', choices=('report', 'settle'))
    args = parser.parse_args()
    event = os.environ.get('GITHUB_EVENT_NAME')
    if (os.environ.get('GITHUB_REF') != 'refs/heads/main' or event not in ('workflow_dispatch', 'schedule')
            or (event == 'schedule' and args.action != 'report')):
        print('Holds require main and explicit maintenance; schedules may only report.', file=sys.stderr)
        return 2
    try:
        script = hold_script(args.action, os.environ)
        connection = connection_env(os.environ.get('SUPABASE_DB_URL', ''))
    except ValueError:
        print('Invalid hold action, fields or database connection; no operation attempted.', file=sys.stderr)
        return 2
    env = {key: value for key, value in os.environ.items() if not key.startswith('PG') and key != 'SUPABASE_DB_URL'}
    env.update(connection)
    command = ['docker', 'run', '--rm', '--interactive']
    for key in connection: command.extend(['--env', key])
    command.extend([POSTGRES_CLIENT_IMAGE, 'psql', '-X', '--no-password', '--quiet', '--tuples-only', '--no-align', '--set=ON_ERROR_STOP=1'])
    try:
        result = subprocess.run(command, input=script, text=True, capture_output=True, env=env, timeout=45)
        if result.returncode:
            raise ValueError('Database operation failed')
        data = json.loads(result.stdout)
        if args.action == 'report':
            if not isinstance(data, list): raise ValueError('Invalid report')
            print(json.dumps({'count': len(data), 'holds': data}))
            if data and (event == 'schedule' or os.environ.get('HOLD_FAIL_IF_STUCK') == 'true'):
                print('Stuck holds require manual review; no settlement was attempted.', file=sys.stderr)
                return 1
        else:
            if not isinstance(data, dict) or data.get('hold_id') != str(UUID(os.environ['HOLD_ID'])):
                raise ValueError('Invalid settlement result')
            print(json.dumps(data))
        return 0
    except (ValueError, OSError, subprocess.TimeoutExpired):
        print('Hold operation failed; connection details and database errors are withheld. Inspect the hold before retrying; any settlement retry must keep the same outcome and note.', file=sys.stderr)
        return 1


if __name__ == '__main__':
    sys.exit(main())
