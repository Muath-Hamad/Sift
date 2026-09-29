-- 0010: a rule may name messages it leaves alone (task 10.4).
--
-- The "Error line" built-in turned two lines Android itself writes at E
-- in a healthy app's process into medium events: ART's "Not starting
-- debugger since process cannot load the jdwp agent." at every start of a
-- build that is not debuggable, and androidx.biometric's "Unable to
-- cancel authentication. BiometricFragment not found." A rule's
-- msg_exclude_regex names messages it never fires on. A built-in gets
-- its pattern from the release at every start (store.SeedRules); a
-- custom rule's is empty until the admin sets one.

ALTER TABLE rules ADD COLUMN msg_exclude_regex TEXT;
