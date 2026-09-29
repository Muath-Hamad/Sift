-- 0008: the reason picked in the Android feedback form, on its own (task 10.2).
--
-- The Android export's Feedback.txt carries "Reason: <category>", a value
-- the user picks from a fixed list, and "Comment: <text>". Ingest shows
-- them as one message, "reason — comment", and that stays the quote (the
-- owner's decision of 2026-09-19); the reason is kept here as well so the
-- submissions list can be filtered by it.
--
-- Rows from before are filled from their message where it has that
-- shape: an Android report that came in a zip whose message holds " — "
-- after a first part of one short line. A feedback form with a reason
-- and no comment left only the reason, which reads like any comment; it
-- stays unset until the report is uploaded again.

ALTER TABLE submissions ADD COLUMN feedback_reason TEXT;

UPDATE submissions
   SET feedback_reason = substr(user_message, 1, instr(user_message, ' — ') - 1)
 WHERE platform = 'android'
   AND container_type = 'zip'
   AND instr(user_message, ' — ') BETWEEN 2 AND 61
   AND instr(substr(user_message, 1, instr(user_message, ' — ') - 1), char(10)) = 0;
