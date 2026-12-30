-- +goose Up
-- pending: the person signed up and no admin has approved the account.
-- must_change_password: somebody else chose the password.
ALTER TABLE users ADD COLUMN pending INTEGER NOT NULL DEFAULT 0;
ALTER TABLE users ADD COLUMN must_change_password INTEGER NOT NULL DEFAULT 0;
