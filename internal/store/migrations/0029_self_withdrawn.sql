-- Marks a withdrawal made by the track's own uploader. Only those can be
-- undone from /me: a moderator's takedown must not be.
ALTER TABLE subtitle_tracks
    ADD COLUMN self_withdrawn boolean NOT NULL DEFAULT false;
