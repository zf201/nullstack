-- +goose Up
CREATE TABLE users (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name       text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 100),
    email      text NOT NULL CHECK (char_length(email) BETWEEN 1 AND 254),
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX users_email_key ON users (lower(email));

-- Who is signed in, in which browser. The token itself is only in a cookie there.
-- Leave the three tables below out of backups: a restored one would bring back
-- sessions that people have ended.
CREATE TABLE sessions (
    token_hash   bytea PRIMARY KEY,
    user_id      uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    created_at   timestamptz NOT NULL DEFAULT now(),
    last_used_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX sessions_user ON sessions (user_id);

-- One for each time somebody asked for a code. The name is that of a new account,
-- and NULL if somebody signs in. is_planned says that a job has decided about its mail.
-- code_hash is NULL until the mail is sent, and stays so if the address has no account
-- to sign in to.
CREATE TABLE sign_in_requests (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    token_hash bytea NOT NULL UNIQUE,
    email      text NOT NULL,
    name       text,
    code_hash  bytea,
    attempts   integer NOT NULL DEFAULT 0,
    is_planned boolean NOT NULL DEFAULT false,
    expires_at timestamptz NOT NULL
);

CREATE INDEX sign_in_requests_to_plan ON sign_in_requests (expires_at) WHERE NOT is_planned;

-- How many mails were asked for. The key is a keyed hash of an address or a network.
CREATE TABLE sign_in_limits (
    key       bytea PRIMARY KEY,
    used      integer NOT NULL,
    resets_at timestamptz NOT NULL
);
