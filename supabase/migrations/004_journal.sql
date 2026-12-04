-- Per-user trade journal entries (Journal page composer + feed)
create table if not exists public.journal_entries (
  id          uuid primary key default gen_random_uuid(),
  user_id     uuid not null references auth.users(id) on delete cascade,
  symbol      text not null,
  entry_type  text not null default 'observation', -- observation | entry | exit | review
  note        text not null,
  created_at  timestamptz default now() not null
);

alter table public.journal_entries enable row level security;

create policy "Users can manage own journal"
  on public.journal_entries for all
  using (auth.uid() = user_id)
  with check (auth.uid() = user_id);

create index if not exists journal_entries_user_created_idx
  on public.journal_entries (user_id, created_at desc);
