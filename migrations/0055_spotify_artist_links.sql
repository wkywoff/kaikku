ALTER TABLE spotify_artists ADD COLUMN links JSONB NOT NULL DEFAULT '[]';

UPDATE spotify_artists SET stats_at = NULL WHERE spotify_id IS NOT NULL;
