-- 0042_admin_keyset.up.sql
--
-- The server now seals the admin's own secrets with a keyset of its own, and moves the ones it holds at its
-- first start. No column changes; the version does, so undoing an upgrade puts back the database and the keys
-- together: the release before can't open what was moved.

COMMENT ON COLUMN operator_settings.sealed IS 'dns: the admin''s keyset; every other key: the webmail''s';
COMMENT ON COLUMN acme_accounts.key_sealed IS 'the admin''s keyset';
COMMENT ON COLUMN import_mailboxes.password_sealed IS 'the admin''s keyset';
