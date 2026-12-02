-- The podcast categories each person picked for their Popular rows: Apple's
-- top-level genre ids (the list in server/internal/podcasts/charts.go),
-- comma separated, in the order picked. A row means the person has chosen,
-- even if they chose none; with no row, the phone asks on first open. Each
-- account and household profile has its own, since profiles share a phone.
CREATE TABLE podcast_categories (
    user_id   INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    genre_ids TEXT NOT NULL DEFAULT '',
    chosen_at INTEGER NOT NULL
);
