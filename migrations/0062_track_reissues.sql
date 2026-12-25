CREATE TABLE track_checks (
    deezer_id    TEXT PRIMARY KEY,
    checked_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    album_id     TEXT,
    dead_cover   TEXT,
    successor_id TEXT,
    successor    JSONB
);
CREATE INDEX idx_track_checks_successor ON track_checks (successor_id) WHERE successor_id IS NOT NULL;
