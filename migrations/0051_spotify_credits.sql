CREATE TABLE spotify_credits (
    deezer_id  TEXT PRIMARY KEY,
    spotify_id TEXT,
    credits    JSONB NOT NULL DEFAULT '{"sources":[],"people":[]}',
    checked_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
