-- Multi-tenant trade notes: structured index over canonical .md files in R2.
-- R2 object (r2_key) is the source of truth; this table is rebuildable from it
-- via scripts/rebuild-notes-index.js.
create table if not exists public.trade_notes (
  id            uuid primary key default gen_random_uuid(),
  user_id       uuid not null references auth.users(id) on delete cascade,
  symbol_base   text not null,
  symbol_raw    text,
  note_date     date not null,
  direction     text,
  entry_price   numeric,
  stop_loss     numeric,
  take_profit   numeric,
  risk_reward   numeric,
  outcome       text,
  confidence    smallint,
  analysis_type text,
  source        text not null default 'web_form',
  r2_key        text not null,
  body_hash     text not null,
  created_at    timestamptz default now() not null,
  updated_at    timestamptz default now() not null,
  unique (user_id, r2_key)
);

alter table public.trade_notes enable row level security;

create policy "Users can manage own trade notes"
  on public.trade_notes for all
  using (auth.uid() = user_id)
  with check (auth.uid() = user_id);

create index if not exists trade_notes_user_symbol_date_idx
  on public.trade_notes (user_id, symbol_base, note_date desc);

create index if not exists trade_notes_user_hash_idx
  on public.trade_notes (user_id, body_hash);

-- Recent N notes for one user+symbol — the only read path chat injection needs.
create or replace function public.get_recent_notes(uid uuid, sym text, lim int default 6)
returns setof public.trade_notes
language sql stable security definer as $$
  select * from public.trade_notes
  where user_id = uid and symbol_base = sym
  order by note_date desc, created_at desc
  limit lim;
$$;

-- Sanitized per-symbol aggregate (counts only, no prices/individual trades).
-- Used as the "basic" chat context for users with no notes of their own.
create or replace function public.get_symbol_aggregate(uid uuid, sym text)
returns table(total int, longs int, shorts int, wins int, losses int)
language sql stable security definer as $$
  select
    count(*)::int,
    count(*) filter (where direction = 'long')::int,
    count(*) filter (where direction = 'short')::int,
    count(*) filter (where outcome = 'win')::int,
    count(*) filter (where outcome = 'loss')::int
  from public.trade_notes
  where user_id = uid and symbol_base = sym;
$$;
