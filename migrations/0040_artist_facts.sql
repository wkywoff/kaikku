CREATE TABLE artist_facts (
    deezer_id  TEXT PRIMARY KEY,
    mbid       UUID,
    kind       TEXT NOT NULL DEFAULT '',
    country    TEXT NOT NULL DEFAULT '',
    place_en   TEXT NOT NULL DEFAULT '',
    place_ru   TEXT NOT NULL DEFAULT '',
    began      TEXT NOT NULL DEFAULT '',
    ended      TEXT NOT NULL DEFAULT '',
    checked_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

DELETE FROM artist_bios WHERE source = 'lastfm';
DELETE FROM artist_tags WHERE NOT custom AND COALESCE(name, '') = '';
