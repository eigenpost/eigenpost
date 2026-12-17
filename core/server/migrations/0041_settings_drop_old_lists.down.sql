-- 0041_settings_drop_old_lists.down.sql
--
-- The table takes the old keys again; their rows, never read, are not brought back.

ALTER TABLE operator_settings DROP CONSTRAINT operator_settings_key_check;
ALTER TABLE operator_settings ADD CONSTRAINT operator_settings_key_check CHECK (key IN (
    'signIn', 'addAccount', 'assistants', 'mailServers', 'externalAccounts', 'access', 'webmail', 'systemMail', 'adminHosts',
    'dns', 'humanCheck', 'versionCheck'
));
