-- 0036_data_on_mail_server.down.sql
--
-- Held messages stay in mox's queue and still go out; only their rows go, since a release without the
-- held path can neither show nor cancel them. Turned back to waiting they would be sent twice.

DROP TABLE data_moves;
DELETE FROM scheduled_sends WHERE state = 'held';
ALTER TABLE scheduled_sends DROP COLUMN queue_id;
ALTER TABLE scheduled_sends DROP CONSTRAINT scheduled_sends_state_check;
ALTER TABLE scheduled_sends ADD CONSTRAINT scheduled_sends_state_check
    CHECK (state IN ('waiting', 'sending', 'failed', 'sent'));
