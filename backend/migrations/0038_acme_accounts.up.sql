-- 0038_acme_accounts.up.sql
--
-- The ACME accounts Eigenpost orders certificates with by DNS proof: one per ACME directory, made at
-- the first order, its private key sealed with the keyset (bound to the directory). The certificates
-- themselves live only on the mail server. Older releases never read the table.

CREATE TABLE acme_accounts (
    directory  TEXT PRIMARY KEY CHECK (directory <> ''),
    key_sealed BYTEA NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
