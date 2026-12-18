ALTER TABLE spotify_artists
    ADD COLUMN avatar_url TEXT NOT NULL DEFAULT '',
    ADD COLUMN biography  TEXT NOT NULL DEFAULT '';

UPDATE spotify_artists SET stats_at = NULL WHERE spotify_id IS NOT NULL;
