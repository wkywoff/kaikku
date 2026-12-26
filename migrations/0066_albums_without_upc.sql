DELETE FROM deezer_cache WHERE key LIKE 'album:%' AND NOT data ? 'upc';

DELETE FROM spotify_albums WHERE spotify_id IS NULL AND matched_by = '';
