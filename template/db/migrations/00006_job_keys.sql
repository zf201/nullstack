-- +goose Up
-- The keys of jobs.InsertOnceTx: a job whose kind and key are here is not saved
-- again. They are in the backups, so a restored app saves none again that was saved
-- before the backup. Of later ones it knows nothing.
CREATE TABLE job_keys (
    kind       text NOT NULL,
    key        text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (kind, key)
);
