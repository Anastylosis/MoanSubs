-- Backs /browse?studio= and the studio list, both case-insensitive.
CREATE INDEX releases_studio_idx ON releases (lower(studio)) WHERE studio IS NOT NULL;
