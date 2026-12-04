-- Per-user watchlist (replaces localStorage ab-watchlist-favs)
create table if not exists public.watchlist (
  id          uuid primary key default gen_random_uuid(),
  user_id     uuid not null references auth.users(id) on delete cascade,
  symbol      text not null,
  exchange    text not null,
  sort        int  not null default 0,
  created_at  timestamptz default now() not null,
  unique (user_id, symbol, exchange)
);

alter table public.watchlist enable row level security;

create policy "Users can manage own watchlist"
  on public.watchlist for all
  using (auth.uid() = user_id)
  with check (auth.uid() = user_id);

-- Per-user settings: theme, lang, default symbol, journal toggle
create table if not exists public.user_settings (
  user_id          uuid primary key references auth.users(id) on delete cascade,
  theme            text,
  lang             text,
  default_symbol   text,
  use_owner_journal bool not null default false,
  updated_at       timestamptz default now() not null
);

alter table public.user_settings enable row level security;

create policy "Users can manage own settings"
  on public.user_settings for all
  using (auth.uid() = user_id)
  with check (auth.uid() = user_id);
