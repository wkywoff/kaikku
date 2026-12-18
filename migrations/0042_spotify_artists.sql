CREATE TABLE spotify_artists (
    deezer_id         TEXT PRIMARY KEY,
    spotify_id        TEXT,
    matched_by        TEXT NOT NULL DEFAULT '',
    followers         BIGINT,
    monthly_listeners BIGINT,
    matched_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    stats_at          TIMESTAMPTZ
);
