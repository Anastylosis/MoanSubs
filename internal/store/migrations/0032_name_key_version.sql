-- Which rules releases.name_tokens and name_codes were computed with
-- (subtitlematch.KeyVersion). 1 is everything before versions were counted.
CREATE TABLE name_key_version (version int NOT NULL);
INSERT INTO name_key_version (version) VALUES (1);
