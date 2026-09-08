-- 0005: sessions carry a role (task 1.2, viewer access).
--
-- Until now every session was the admin's. A viewer — someone who may read
-- reports but not add or change anything — gets a session of its own kind
-- when SIFT_VIEWER_ACCESS=password, and the middleware refuses it every
-- write. Existing sessions were all opened with the admin password, so they
-- keep the admin role.

ALTER TABLE sessions ADD COLUMN role TEXT NOT NULL DEFAULT 'admin';
