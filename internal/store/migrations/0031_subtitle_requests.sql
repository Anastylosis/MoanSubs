-- "I want this subtitled". Kept apart from releases, which only exist once
-- they have a subtitle: a request names a video by fingerprint and whether
-- it has been answered is worked out on read.
CREATE TABLE subtitle_requests (
    id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    oshash      char(16) NOT NULL,
    phash       bigint,
    phash_b0    smallint,
    phash_b1    smallint,
    phash_b2    smallint,
    phash_b3    smallint,
    phash_b4    smallint,
    duration_ms bigint NOT NULL,
    lang        text NOT NULL,
    title       text,
    created_at  timestamptz NOT NULL DEFAULT now(),
    -- A moderator's removal. The row stays so it can't simply be filed again.
    removed_at  timestamptz,
    UNIQUE (oshash, lang)
);

CREATE TABLE subtitle_request_people (
    request_id bigint NOT NULL REFERENCES subtitle_requests (id) ON DELETE CASCADE,
    account_id bigint NOT NULL REFERENCES accounts (id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (request_id, account_id)
);

CREATE INDEX subtitle_request_people_account_idx ON subtitle_request_people (account_id);
