-- IPTV providers added in the web app (plan step 7, docs/plans/2026-11-24-logins-and-stores.md).
-- A playlist now comes from vcrx.yaml (origin 'config', re-applied at every
-- start and read-only in Settings) or from Settings > IPTV (origin 'admin',
-- kept here and edited there). Every row that exists already came from
-- vcrx.yaml, so the default keeps them as they were: same id, so their
-- channels' numbers and enabled flags stay. max_streams is the provider's own
-- connection limit (0: none), for vcrx.yaml's too, so the watch path reads one place.
ALTER TABLE live_sources ADD COLUMN origin TEXT NOT NULL DEFAULT 'config' CHECK (origin IN ('config', 'admin'));
ALTER TABLE live_sources ADD COLUMN max_streams INTEGER NOT NULL DEFAULT 0 CHECK (max_streams >= 0);
