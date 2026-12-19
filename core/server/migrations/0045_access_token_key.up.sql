-- 0045_access_token_key.up.sql
--
-- The public half of the key auth signs access tokens with, for the services that check them. The private
-- half never leaves auth's own files.

CREATE TABLE access_token_key (
    id         SMALLINT PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    public_key BYTEA NOT NULL CHECK (length(public_key) = 32),
    made_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TRIGGER announce_change AFTER INSERT OR UPDATE ON access_token_key
    FOR EACH STATEMENT EXECUTE FUNCTION announce_change('tokenkey');
