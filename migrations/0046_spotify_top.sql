ALTER TABLE spotify_artists ADD COLUMN top JSONB NOT NULL DEFAULT '[]';

CREATE TABLE spotify_tracks (
    spotify_id TEXT PRIMARY KEY,
    isrc       TEXT NOT NULL DEFAULT '',
    deezer_id  TEXT,
    meta       JSONB,
    checked_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

UPDATE spotify_artists SET stats_at = NULL WHERE spotify_id IS NOT NULL;
