"""Translate an owner-supplied PostgreSQL URI into explicit libpq environment fields."""
from urllib.parse import parse_qs, unquote, urlsplit

POSTGRES_CLIENT_IMAGE = "postgres:18@sha256:64c8b0d31e4ab6ea665e8426ea406a94bf52de3c05b3a4a8bf713704eefa9328"


def connection_env(value):
    url = urlsplit(value)
    query = parse_qs(url.query, keep_blank_values=True)
    if (url.scheme not in ('postgres', 'postgresql') or not url.hostname or not url.username
            or not url.password or not url.path.startswith('/') or not url.path[1:]
            or url.fragment or set(query) - {'sslmode', 'options'}
            or any(len(values) != 1 for values in query.values())):
        raise ValueError('A complete PostgreSQL connection URL is required')
    mode = query.get('sslmode', ['require'])[0]
    if mode not in ('require', 'verify-ca', 'verify-full'):
        raise ValueError('Database TLS is required')
    env = {'PGHOST': unquote(url.hostname), 'PGPORT': str(url.port or 5432),
           'PGUSER': unquote(url.username), 'PGPASSWORD': unquote(url.password),
           'PGDATABASE': unquote(url.path[1:]), 'PGSSLMODE': mode, 'PGCONNECT_TIMEOUT': '10'}
    if query.get('options'): env['PGOPTIONS'] = query['options'][0]
    if any(any(char in item for char in '\x00\r\n') for item in env.values()):
        raise ValueError('Invalid database connection field')
    return env
