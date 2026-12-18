UPDATE spotify_artists SET stats_at = NULL WHERE spotify_id IS NOT NULL AND header_url = '';
