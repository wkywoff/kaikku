DELETE FROM spotify_deezer d
 USING spotify_artists a
 WHERE (d.spotify_id = a.spotify_id AND d.deezer_id IS NULL)
    OR (a.matched_by = 'manual'
        AND ((d.spotify_id = a.spotify_id AND d.deezer_id <> a.deezer_id)
          OR (d.deezer_id = a.deezer_id AND d.spotify_id IS DISTINCT FROM a.spotify_id)));
