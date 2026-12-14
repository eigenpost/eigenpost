-- 0036_data_on_mail_server.up.sql
--
-- A message scheduled on the bundled mox is handed to mox at once, held in its queue until its time,
-- so it goes out with the webmail stopped. Its row stays, held, with mox's id of the submission (its
-- BaseID) so it can be taken back or released; the scheduler only tidies up once mox has sent it.
-- The previous release claims only waiting rows and cancels only waiting and failed ones, so it leaves
-- held rows to mox.
--
-- data_moves records, per person and kind, that their data of that kind now lives on mox, and how
-- many items moved.

ALTER TABLE scheduled_sends DROP CONSTRAINT scheduled_sends_state_check;
ALTER TABLE scheduled_sends ADD CONSTRAINT scheduled_sends_state_check
    CHECK (state IN ('waiting', 'sending', 'failed', 'sent', 'held'));
ALTER TABLE scheduled_sends ADD COLUMN queue_id BIGINT;

CREATE TABLE data_moves (
    user_id  UUID NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    kind     TEXT NOT NULL CHECK (kind IN ('contacts', 'trusted_senders')),
    moved_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    count    INT NOT NULL CHECK (count >= 0),
    PRIMARY KEY (user_id, kind)
);
