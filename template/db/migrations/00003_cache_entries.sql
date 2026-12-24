-- +goose Up
-- The postgres store of platform/cache. Unlogged: faster to write, and emptied
-- after a crash, which a cache may be. The key is a SHA-256 hash.
CREATE UNLOGGED TABLE cache_entries (
    key        bytea PRIMARY KEY,
    value      bytea NOT NULL,
    expires_at timestamptz NOT NULL
);
