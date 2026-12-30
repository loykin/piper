-- +goose Up
-- pending: the person signed up and no admin has approved the account.
-- must_change_password: somebody else chose the password.
ALTER TABLE users ADD COLUMN pending BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE users ADD COLUMN must_change_password BOOLEAN NOT NULL DEFAULT FALSE;
