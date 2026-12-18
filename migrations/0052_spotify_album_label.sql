ALTER TABLE spotify_albums ADD COLUMN label TEXT NOT NULL DEFAULT '';

UPDATE spotify_albums SET stats_at = NULL WHERE spotify_id IS NOT NULL;
