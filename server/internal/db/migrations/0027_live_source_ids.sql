-- The highest id an IPTV source has ever had (plan step 7). live_sources.id
-- has no AUTOINCREMENT, so after the newest provider is removed SQLite would
-- give its id to the next one, and a Settings page left open on the removed
-- provider would edit or remove the new one. New sources take ids above this
-- mark instead. A table of its own, so live_sources is never rebuilt.
CREATE TABLE live_source_ids (
    id   INTEGER PRIMARY KEY CHECK (id = 1),
    high INTEGER NOT NULL
);
INSERT INTO live_source_ids (id, high) SELECT 1, COALESCE(MAX(id), 0) FROM live_sources;
