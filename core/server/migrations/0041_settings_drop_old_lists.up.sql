-- 0041_settings_drop_old_lists.up.sql
--
-- The sign-in lists (signIn, addAccount) and the outside services' rules (externalAccounts) were replaced by the
-- access setting and have not been read since; their rows go, and the table no longer takes their keys.

DELETE FROM operator_settings WHERE key IN ('signIn', 'addAccount', 'externalAccounts');
ALTER TABLE operator_settings DROP CONSTRAINT operator_settings_key_check;
ALTER TABLE operator_settings ADD CONSTRAINT operator_settings_key_check CHECK (key IN (
    'assistants', 'mailServers', 'access', 'webmail', 'systemMail', 'adminHosts', 'dns', 'humanCheck', 'versionCheck'
));
