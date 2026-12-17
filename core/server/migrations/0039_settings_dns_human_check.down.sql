-- 0039_settings_dns_human_check.down.sql

DELETE FROM operator_settings WHERE key IN ('dns', 'humanCheck');
ALTER TABLE operator_settings DROP CONSTRAINT operator_settings_sealed_key;
ALTER TABLE operator_settings ADD CONSTRAINT operator_settings_sealed_key CHECK (sealed IS NULL OR key = 'systemMail');
ALTER TABLE operator_settings DROP CONSTRAINT operator_settings_key_check;
ALTER TABLE operator_settings ADD CONSTRAINT operator_settings_key_check CHECK (key IN (
    'signIn', 'addAccount', 'assistants', 'mailServers', 'externalAccounts', 'access', 'webmail', 'systemMail', 'adminHosts'
));
