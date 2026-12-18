ALTER TABLE spotify_artists ADD COLUMN related JSONB NOT NULL DEFAULT '[]';

CREATE TABLE spotify_deezer (
    spotify_id  TEXT PRIMARY KEY,
    deezer_id   TEXT,
    deezer_name TEXT NOT NULL DEFAULT '',
    deezer_pic  TEXT NOT NULL DEFAULT '',
    checked_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

UPDATE spotify_artists SET stats_at = NULL WHERE spotify_id IS NOT NULL;
