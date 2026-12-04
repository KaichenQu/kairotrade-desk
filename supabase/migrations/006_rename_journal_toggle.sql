-- The toggle no longer means "inject the owner's journal" — every user now has
-- their own trade notes injected. Rename to match, and add the counter that
-- tracks free AI-parsed imports (first N are free, see server/credit-rules.js).
alter table public.user_settings rename column use_owner_journal to use_trade_notes;
alter table public.user_settings add column if not exists ai_import_count int not null default 0;
