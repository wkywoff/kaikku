CREATE INDEX idx_plays_song ON plays (deezer_id);
CREATE INDEX idx_plays_album ON plays ((meta->>'album_id'));
