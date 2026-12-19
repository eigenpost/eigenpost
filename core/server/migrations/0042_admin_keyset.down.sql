-- 0042_admin_keyset.down.sql
--
-- Values already sealed with the admin's keyset stay so; the release before can't open them.

COMMENT ON COLUMN operator_settings.sealed IS NULL;
COMMENT ON COLUMN acme_accounts.key_sealed IS NULL;
COMMENT ON COLUMN import_mailboxes.password_sealed IS NULL;
