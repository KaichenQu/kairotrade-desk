"""Offline backup encryption, integrity, and retention tests."""
import importlib.util
import os
import sys
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch
sys.path.insert(0, str(Path(__file__).resolve().parents[2] / 'scripts'))
SPEC = importlib.util.spec_from_file_location('backup', Path(__file__).resolve().parents[2] / 'scripts/backup.py')
BACKUP = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(BACKUP)

class BackupTests(unittest.TestCase):
    def test_encrypt_roundtrip_and_tamper_refusal(self):
        with tempfile.TemporaryDirectory() as folder, patch.dict(os.environ, {'BACKUP_ENCRYPTION_KEY': 'fixture-key-' * 5}):
            root = Path(folder); source = root / 'source'; encrypted = root / 'encrypted'; target = root / 'restored'
            source.write_bytes(b'fixture database bytes')
            BACKUP.crypt(source, encrypted)
            self.assertNotIn(source.read_bytes(), encrypted.read_bytes())
            BACKUP.crypt(encrypted, target, decrypt=True)
            self.assertEqual(source.read_bytes(), target.read_bytes())
            content = bytearray(encrypted.read_bytes()); content[15] ^= 1; encrypted.write_bytes(content)
            target.unlink()
            with self.assertRaises(ValueError): BACKUP.crypt(encrypted, target, decrypt=True)
            self.assertFalse(target.exists())

    def test_upload_retains_only_current_and_one_previous(self):
        with patch.object(BACKUP, 'r2', return_value=True) as request:
            source = Path('/fixture/encrypted')
            BACKUP.upload(source, 'database')
            self.assertEqual([c.args for c in request.call_args_list], [('HEAD', 'backups/kairotrade/database.current.enc'), ('PUT', 'backups/kairotrade/database.previous.enc'), ('PUT', 'backups/kairotrade/database.current.enc')])
            self.assertEqual(request.call_args_list[1].kwargs['copy_source'], 'backups/kairotrade/database.current.enc')
        with patch.object(BACKUP, 'r2', return_value=False) as request:
            BACKUP.upload(source, 'database'); self.assertEqual(request.call_count, 2)

    def test_dump_receives_split_libpq_fields_without_credentials_in_argv(self):
        url = 'postgresql://fixture:private%3Apassword@db.example:6543/kairo?sslmode=require'
        def dump(command, **kwargs):
            env = kwargs['env']
            expected = {'PGHOST':'db.example','PGPORT':'6543','PGUSER':'fixture','PGPASSWORD':'private:password','PGDATABASE':'kairo','PGSSLMODE':'require'}
            self.assertEqual({key:env[key] for key in expected}, expected)
            self.assertNotIn(url, str(command)); self.assertNotIn('private:password', str(command))
            self.assertNotIn('SUPABASE_DB_URL', env)
            for key in expected: self.assertIn(key, command)
            kwargs['stdout'].write(b'fixture dump')
            return type('Result', (), {'returncode':0})()
        with patch.dict(os.environ, {'SUPABASE_DB_URL':url,'BACKUP_ENCRYPTION_KEY':'fixture-key-'*5}), patch('sys.argv',['backup.py','run']), patch.object(BACKUP.subprocess,'run',side_effect=dump), patch.object(BACKUP,'crypt'), patch.object(BACKUP,'upload'):
            self.assertEqual(BACKUP.main(),0)
