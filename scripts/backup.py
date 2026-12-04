#!/usr/bin/env python3
"""Encrypted database/manual-signal backups with two retained objects per dataset."""
import argparse
import hashlib
import hmac
import http.client
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile
from datetime import datetime, timezone
from urllib.parse import quote
from postgres_connection import POSTGRES_CLIENT_IMAGE, connection_env

MAGIC = b'KAIROBK1'


def backup_key():
    key = os.environ.get('BACKUP_ENCRYPTION_KEY', '')
    if len(key) < 32:
        raise ValueError('A backup encryption key of at least 32 characters is required')
    return hashlib.sha256(b'kairo-backup-integrity\0' + key.encode()).digest()


def crypt(source, target, decrypt=False):
    key = backup_key()
    with tempfile.TemporaryDirectory(prefix='kairo-backup-') as folder:
        cipher = Path(folder) / 'cipher'
        if decrypt:
            size = source.stat().st_size
            if size < len(MAGIC) + 32:
                raise ValueError('Invalid encrypted backup')
            mac = hmac.new(key, digestmod='sha256')
            with source.open('rb') as stream, cipher.open('wb') as output:
                header = stream.read(len(MAGIC)); mac.update(header)
                if header != MAGIC: raise ValueError('Unsupported encrypted backup')
                remaining = size - len(MAGIC) - 32
                while remaining:
                    chunk = stream.read(min(1 << 20, remaining))
                    if not chunk: raise ValueError('Truncated encrypted backup')
                    mac.update(chunk); output.write(chunk); remaining -= len(chunk)
                if not hmac.compare_digest(mac.digest(), stream.read(32)):
                    raise ValueError('Backup authentication failed')
        command = ['openssl', 'enc', '-aes-256-cbc', '-pbkdf2', '-iter', '200000', '-pass', 'env:BACKUP_ENCRYPTION_KEY']
        if decrypt: command.append('-d')
        result = subprocess.run(command + ['-in', str(cipher if decrypt else source), '-out', str(target if decrypt else cipher)], capture_output=True, timeout=300)
        if result.returncode: raise ValueError('Backup encryption/decryption failed')
        if not decrypt:
            mac = hmac.new(key, digestmod='sha256')
            with target.open('wb') as output, cipher.open('rb') as stream:
                output.write(MAGIC); mac.update(MAGIC)
                while chunk := stream.read(1 << 20): output.write(chunk); mac.update(chunk)
                output.write(mac.digest())
        target.chmod(0o600)


def r2(method, object_key, source=None, copy_source=None):
    account = os.environ.get('R2_ACCOUNT_ID', '')
    bucket = os.environ.get('R2_BUCKET', '')
    access = os.environ.get('R2_ACCESS_KEY_ID', '')
    secret = os.environ.get('R2_SECRET_ACCESS_KEY', '')
    if not re.fullmatch(r'[a-f0-9]{32}', account) or not re.fullmatch(r'[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]', bucket) or not access or not secret:
        raise ValueError('R2 backup settings are incomplete')
    host = account + '.r2.cloudflarestorage.com'
    path = '/' + quote(bucket, safe='') + '/' + quote(object_key, safe='/')
    now = datetime.now(timezone.utc)
    stamp, day = now.strftime('%Y%m%dT%H%M%SZ'), now.strftime('%Y%m%d')
    with source.open('rb') if source else tempfile.TemporaryFile() as body:
        digest = hashlib.file_digest(body, 'sha256').hexdigest(); body.seek(0)
        headers = {'host':host, 'x-amz-content-sha256':digest, 'x-amz-date':stamp}
        if copy_source: headers['x-amz-copy-source'] = '/' + bucket + '/' + quote(copy_source, safe='/')
        names = ';'.join(sorted(headers))
        canonical = method + '\n' + path + '\n\n' + ''.join(k + ':' + headers[k] + '\n' for k in sorted(headers)) + '\n' + names + '\n' + digest
        scope = day + '/auto/s3/aws4_request'
        signing = ('AWS4' + secret).encode()
        for part in (day, 'auto', 's3', 'aws4_request'): signing = hmac.new(signing, part.encode(), hashlib.sha256).digest()
        signature = hmac.new(signing, ('AWS4-HMAC-SHA256\n' + stamp + '\n' + scope + '\n' + hashlib.sha256(canonical.encode()).hexdigest()).encode(), hashlib.sha256).hexdigest()
        headers['Authorization'] = 'AWS4-HMAC-SHA256 Credential=' + access + '/' + scope + ', SignedHeaders=' + names + ', Signature=' + signature
        headers['Content-Length'] = str(source.stat().st_size if source else 0)
        connection = http.client.HTTPSConnection(host, timeout=60)
        try:
            connection.request(method, path, body=body if source else None, headers=headers)
            response = connection.getresponse()
            content = response.read(1 << 20)
            if response.status == 404 and method == 'HEAD': return False
            if response.status != 200 or (copy_source and b'<Error>' in content): raise ValueError('R2 backup request failed')
            return True
        finally: connection.close()


def upload(source, dataset):
    if dataset not in ('database', 'manual-signals'): raise ValueError('Unknown backup dataset')
    current = 'backups/kairotrade/' + dataset + '.current.enc'
    previous = 'backups/kairotrade/' + dataset + '.previous.enc'
    if r2('HEAD', current): r2('PUT', previous, copy_source=current)
    r2('PUT', current, source=source)


def main():
    os.umask(0o077)
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('phase', choices=('run', 'decrypt'))
    parser.add_argument('--manual-signals', type=Path)
    parser.add_argument('--input', type=Path)
    parser.add_argument('--output', type=Path)
    args = parser.parse_args()
    try:
        backup_key()
        if args.phase == 'decrypt':
            if not args.input or not args.output or args.output.exists(): raise ValueError('Use an existing input and a new output path')
            crypt(args.input, args.output, decrypt=True)
            print('Backup authenticated and decrypted; no database was modified.')
            return 0
        connection = connection_env(os.environ.get('SUPABASE_DB_URL', ''))
        with tempfile.TemporaryDirectory(prefix='kairo-dump-') as folder:
            root = Path(folder); dump = root / 'database.dump'; encrypted = root / 'database.enc'
            env = {key: value for key, value in os.environ.items() if not key.startswith('PG') and key != 'SUPABASE_DB_URL'}
            env.update(connection)
            command = ['docker', 'run', '--rm']
            for key in connection: command.extend(['--env', key])
            command.extend([POSTGRES_CLIENT_IMAGE, 'pg_dump', '--format=custom', '--no-owner', '--no-acl'])
            with dump.open('wb') as output:
                result = subprocess.run(command, stdout=output, stderr=subprocess.PIPE, env=env, timeout=1200)
            if result.returncode or not dump.stat().st_size: raise ValueError('Database dump failed')
            crypt(dump, encrypted); upload(encrypted, 'database')
            if args.manual_signals and args.manual_signals.is_file() and args.manual_signals.stat().st_size > 0:
                crypt(args.manual_signals, encrypted); upload(encrypted, 'manual-signals')
        print('Encrypted backups uploaded; current and one rollback are retained per dataset.')
        return 0
    except (ValueError, OSError, subprocess.TimeoutExpired, http.client.HTTPException):
        print('Backup failed; credentials and remote error bodies are withheld.', file=sys.stderr)
        return 1


if __name__ == '__main__': sys.exit(main())
