# Recovery backups

Run `python3 scripts/backup.py run` from your scheduler with Python 3, Docker and OpenSSL. The script exports a custom-format dump with PostgreSQL 18, encrypts it and uploads it to a private object store. To back up host-local signals, supply a nonempty archive with `--manual-signals PATH`. The script encrypts and uploads it separately after the database backup. Without a usable archive, the previous signals backup stays in place.

| Setting | Source |
|---|---|
| `SUPABASE_DB_URL` | Owner's database connection record or Supabase Connect dialog; use a direct connection or session pooler, not transaction pooling, with TLS |
| `BACKUP_ENCRYPTION_KEY` | Owner-generated random secret of at least 32 characters, also retained in an independent password manager |
| `R2_ACCOUNT_ID`, `R2_BUCKET`, `R2_ACCESS_KEY_ID`, `R2_SECRET_ACCESS_KEY` | Existing owner-controlled R2 account/bucket/token records |

No credential is supplied as a database command argument or written into the dump. Local plaintext exists only in mode-0700 temporary directories and is removed after the job. Artifacts are AES-256-CBC encrypted using OpenSSL PBKDF2 (200,000 iterations), with a separate domain-derived HMAC-SHA256 over the envelope and ciphertext. Decryption verifies integrity before invoking OpenSSL. Losing the encryption key makes these backups unrecoverable.

Under `backups/kairotrade/`, the database and manual-signal archives each use `.current.enc` and `.previous.enc` keys. The upload copies the current backup to the previous key before replacing it. Use a private bucket and a bucket-scoped token. Check the bucket versioning and lifecycle settings if it must retain at most two copies.

## Restore

1. Download the selected current or previous encrypted object from the private R2 dashboard into a new local recovery directory. Retrieve `BACKUP_ENCRYPTION_KEY` from the owner's independent password manager. Do not place it in shell history or a repository file.
2. Authenticate and decrypt to a new output path:

   ```sh
   python3 scripts/backup.py decrypt --input recovery/database.current.enc --output recovery/database.dump
   python3 scripts/backup.py decrypt --input recovery/manual-signals.current.enc --output recovery/manual-signals.tar.gz
   ```

3. Inspect the database archive using PostgreSQL 18 `pg_restore --list recovery/database.dump`. Rehearse recovery in an isolated target with matching extensions and roles. This is a raw full logical archive: Supabase-managed schemas, encryption root keys, role ownership and project settings need platform-specific handling. Do not blindly restore all managed schema DDL into an existing Supabase project. For a clean rehearsed PostgreSQL target, the archive restore command is:

   ```sh
   pg_restore --no-owner --no-acl --exit-on-error --dbname="$RECOVERY_DB_URL" recovery/database.dump
   ```

   `RECOVERY_DB_URL` must identify the isolated recovery target. For Supabase, derive a reviewed restore list with `pg_restore --list`, separate platform-managed schema objects from application schema/data, and use `pg_restore --use-list=<reviewed-list>` against the new project. Apply the [Supabase logical restore guidance](https://supabase.com/docs/guides/platform/migrating-within-supabase/backup-restore), including its encryption-root-key requirements. The raw archive is retained for recovery; this workflow does not claim that managed-project restore has been rehearsed.
4. List the manual-signal tar archive, extract into a new empty recovery directory, and compare its `manual-signals/` contents before an operator replaces host data. Stop writers during replacement and retain one rollback. No restore command in this repository writes to the live host.
5. Verify the schema ledger/RPC, application permissions, account balances, notes and an isolated API's `/healthz` and `/readyz` before any production cutover. Record restore duration and archive date. Keep plaintext recovery material private and remove it after verification.

A logical dump does not include R2 object bytes, Supabase Storage file bytes, platform configuration, provider credentials, or the backup encryption key. The manual-signal archive covers only that directory, not all host cache data. Object-storage backup/versioning and a measured disaster-recovery rehearsal remain operator work.
