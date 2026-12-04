-- Record the existing schema only after checking the latest required contracts.
begin;
set local lock_timeout = '3s';
set local statement_timeout = '30s';
do $$
begin
  if to_regclass('public.credit_unit_ledger') is null
     or to_regclass('public.welcome_question_grants') is null
     or to_regprocedure('public.apply_stripe_payment_with_presentment(uuid,text,text,text,integer,text,integer,bigint,text)') is null
     or not exists (select 1 from pg_proc p join pg_namespace n on n.oid = p.pronamespace
       where n.nspname = 'public' and p.proname = 'apply_stripe_payment'
         and pg_get_functiondef(p.oid) like '%wallet_cny_%') then
    raise exception 'Apply migrations 001 through 013 before recording schema version';
  end if;
end;
$$;
create table public.schema_migrations (
  version integer primary key check (version > 0),
  applied_at timestamptz not null default now()
);
alter table public.schema_migrations enable row level security;
revoke all on public.schema_migrations from public, anon, authenticated, service_role;
insert into public.schema_migrations(version) select generate_series(1, 14);
create function public.schema_version() returns integer
language sql stable security definer set search_path = '' as $$
  select coalesce(min(v.version) - 1, 0) from generate_series(1,
    (select coalesce(max(version), 0) + 1 from public.schema_migrations)) v(version)
  where not exists (select 1 from public.schema_migrations m where m.version = v.version);
$$;
revoke all on function public.schema_version() from public, anon, authenticated;
grant execute on function public.schema_version() to service_role;
notify pgrst, 'reload schema';
commit;
