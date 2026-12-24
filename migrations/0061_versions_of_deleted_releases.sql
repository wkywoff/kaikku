UPDATE albums v SET version_of = NULL
 WHERE v.version_of LIKE 'k%'
   AND NOT EXISTS (SELECT 1 FROM albums m WHERE m.deezer_id = v.version_of);
