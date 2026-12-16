-- 0040_version_check.down.sql

DROP TABLE version_mailed;
DELETE FROM operator_settings WHERE key = 'versionCheck';
ALTER TABLE operator_settings DROP CONSTRAINT operator_settings_key_check;
ALTER TABLE operator_settings ADD CONSTRAINT operator_settings_key_check CHECK (key IN (
    'signIn', 'addAccount', 'assistants', 'mailServers', 'externalAccounts', 'access', 'webmail', 'systemMail', 'adminHosts',
    'dns', 'humanCheck'
));
