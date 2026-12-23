ALTER TABLE spotify_artists ADD COLUMN upcoming JSONB;

UPDATE spotify_artists SET stats_at = NULL WHERE spotify_id IS NOT NULL;
