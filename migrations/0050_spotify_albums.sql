CREATE TABLE spotify_albums (
    deezer_id  TEXT PRIMARY KEY,
    spotify_id TEXT,
    matched_by TEXT NOT NULL DEFAULT '',
    copyright  JSONB NOT NULL DEFAULT '[]',
    plays      JSONB NOT NULL DEFAULT '{}',
    matched_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    stats_at   TIMESTAMPTZ
);
