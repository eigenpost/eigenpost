-- 0043_change_notices.up.sql
--
-- Each change to what the server keeps in memory is announced on the channel eigenpost_changes, so every
-- process that serves it reads it again (core/server/changes). The payload is the table's topic, nothing of the change.

CREATE FUNCTION announce_change() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM pg_notify('eigenpost_changes', TG_ARGV[0]);
    RETURN NULL;
END
$$;

CREATE TRIGGER announce_change AFTER INSERT OR UPDATE OR DELETE OR TRUNCATE ON operator_settings
    FOR EACH STATEMENT EXECUTE FUNCTION announce_change('settings');
CREATE TRIGGER announce_change AFTER INSERT OR UPDATE OR DELETE OR TRUNCATE ON brands
    FOR EACH STATEMENT EXECUTE FUNCTION announce_change('brands');
CREATE TRIGGER announce_change AFTER INSERT OR UPDATE OR DELETE OR TRUNCATE ON brand_assignments
    FOR EACH STATEMENT EXECUTE FUNCTION announce_change('brands');
CREATE TRIGGER announce_change AFTER INSERT OR UPDATE OR DELETE OR TRUNCATE ON provider_settings
    FOR EACH STATEMENT EXECUTE FUNCTION announce_change('providers');
