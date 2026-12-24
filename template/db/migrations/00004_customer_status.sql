-- +goose Up
-- The version counts the changes of a customer, so that nobody overwrites one they
-- have not seen.
ALTER TABLE customers
    ADD COLUMN status  text NOT NULL DEFAULT 'lead' CHECK (status IN ('lead', 'active', 'former')),
    ADD COLUMN notes   text NOT NULL DEFAULT '' CHECK (char_length(notes) <= 2000),
    ADD COLUMN version integer NOT NULL DEFAULT 1;
