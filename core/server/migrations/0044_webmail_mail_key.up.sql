-- 0044_webmail_mail_key.up.sql
--
-- The limited key the webmail signs in to the bundled mail server with. The admin makes it, since that takes
-- the administrator password, and the webmail reads it. A new key is announced as a change of the mail server's
-- domains, so the webmail reads those again, with it.

CREATE TABLE webmail_mail_key (
    id         SMALLINT PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    key_sealed BYTEA NOT NULL,
    made_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);
COMMENT ON COLUMN webmail_mail_key.key_sealed IS 'the webmail''s keyset';

CREATE TRIGGER announce_change AFTER INSERT OR UPDATE ON webmail_mail_key
    FOR EACH STATEMENT EXECUTE FUNCTION announce_change('domains');
