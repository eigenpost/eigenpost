-- 0047_auth_mail_key.up.sql
--
-- The key auth signs in to the bundled mail server with. It sets passwords and changes second factors, so it
-- has a table of its own, which the webmail's database user can't read. The admin makes it, as webmail_mail_key.

CREATE TABLE auth_mail_key (
    id         SMALLINT PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    key_sealed BYTEA NOT NULL,
    made_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);
COMMENT ON COLUMN auth_mail_key.key_sealed IS 'the webmail''s keyset';

CREATE TRIGGER announce_change AFTER INSERT OR UPDATE ON auth_mail_key
    FOR EACH STATEMENT EXECUTE FUNCTION announce_change('domains');
