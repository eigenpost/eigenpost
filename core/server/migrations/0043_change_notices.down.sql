-- 0043_change_notices.down.sql
--
-- Reverses 0043_change_notices.up.sql.

DROP TRIGGER IF EXISTS announce_change ON provider_settings;
DROP TRIGGER IF EXISTS announce_change ON brand_assignments;
DROP TRIGGER IF EXISTS announce_change ON brands;
DROP TRIGGER IF EXISTS announce_change ON operator_settings;
DROP FUNCTION IF EXISTS announce_change();
