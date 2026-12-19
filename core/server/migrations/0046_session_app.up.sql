-- 0046_session_app.up.sql
--
-- The app a session was made in: it is good there alone. Sessions from before are the webmail's, so
-- administrators sign in to the admin app once more.

ALTER TABLE sessions ADD COLUMN app TEXT NOT NULL DEFAULT 'webmail' CHECK (app IN ('webmail', 'admin'));
