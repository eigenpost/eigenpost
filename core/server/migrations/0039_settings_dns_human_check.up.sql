-- 0039_settings_dns_human_check.up.sql
--
-- The DNS provider and the human check are settings the admin app saves, each with a sealed secret, but the
-- table's checks were written before they existed: every save of either was refused.

ALTER TABLE operator_settings DROP CONSTRAINT operator_settings_key_check;
ALTER TABLE operator_settings ADD CONSTRAINT operator_settings_key_check CHECK (key IN (
    'signIn', 'addAccount', 'assistants', 'mailServers', 'externalAccounts', 'access', 'webmail', 'systemMail', 'adminHosts',
    'dns', 'humanCheck'
));
ALTER TABLE operator_settings DROP CONSTRAINT operator_settings_sealed_key;
ALTER TABLE operator_settings ADD CONSTRAINT operator_settings_sealed_key
    CHECK (sealed IS NULL OR key IN ('systemMail', 'dns', 'humanCheck'));
