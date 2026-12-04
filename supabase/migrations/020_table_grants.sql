-- Production lacked DML grants on tables created before 007. The owner applied these by hand in the SQL editor on 2026-10-28; grants are idempotent, so re-applying here is safe and only the ledger row is new.
-- Apply after 019; core readiness remains 17. Rollback: revoke the same privileges.
begin;
set local lock_timeout = '3s';
set local statement_timeout = '30s';
do $$ begin
  if public.schema_version() <> 19 then raise exception 'Apply migrations through 019 first'; end if;
end; $$;
-- Sentiment targets read the owner's watchlist server-side with the service-role key (was HTTP 403).
grant select on table public.watchlist to service_role;
-- The web watchlist upserts and deletes rows as the signed-in user under the own-row RLS policy.
grant select, insert, update, delete on table public.watchlist to authenticated;
-- internal/accounts/journal.go serves GET, POST and DELETE through the service-role key.
grant select, insert, delete on table public.journal_entries to service_role;
insert into public.schema_migrations(version) values (20);
notify pgrst, 'reload schema';
commit;
