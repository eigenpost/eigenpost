-- 0040_version_check.up.sql
--
-- The check for new Eigenpost versions is a setting (versionCheck), and the administrators are mailed once
-- per new version: the last version mailed is kept so a restart doesn't mail again.

ALTER TABLE operator_settings DROP CONSTRAINT operator_settings_key_check;
ALTER TABLE operator_settings ADD CONSTRAINT operator_settings_key_check CHECK (key IN (
    'signIn', 'addAccount', 'assistants', 'mailServers', 'externalAccounts', 'access', 'webmail', 'systemMail', 'adminHosts',
    'dns', 'humanCheck', 'versionCheck'
));

CREATE TABLE version_mailed (
    id      SMALLINT PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    version TEXT NOT NULL
);
