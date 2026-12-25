CREATE VIEW song_versions AS
SELECT deezer_id, successor_id AS version_id FROM track_checks WHERE successor_id IS NOT NULL
UNION
SELECT successor_id, deezer_id FROM track_checks WHERE successor_id IS NOT NULL
UNION
SELECT a.deezer_id, b.deezer_id
  FROM track_checks a JOIN track_checks b ON b.successor_id = a.successor_id AND b.deezer_id <> a.deezer_id;
