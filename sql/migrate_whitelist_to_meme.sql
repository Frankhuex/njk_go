WITH normalized AS (
    SELECT DISTINCT
        regexp_replace(btrim(image_hash), '^p:', '') AS phash
    FROM img_whitelist
)
INSERT INTO meme (sha256, phash, file_name)
SELECT '', n.phash, ''
FROM normalized n
WHERE n.phash <> ''
  AND NOT EXISTS (
      SELECT 1
      FROM meme m
      WHERE m.phash = n.phash
  );