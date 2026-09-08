# Format references

Long-form descriptions of each platform's debug-log format, written from real samples. The architecture doc (§6) reproduces the essentials so it is self-contained; these are the complete references.

| File | Status |
|---|---|
| `signal-debuglog-anatomy.md` | **Written 2026-09-08 (SIF-76)** from the owner's real 5.24.7.40 export (a Samsung on Android 13) plus the Signal-Android `v5.24.7` source; every claim cites a line of `testdata/android/debuglog-mock-5.24.7.40.txt`, a member of that zip or a source file. Covers the zip layout with its `Feedback.txt`, the sixteen sections and the one the fork drops, the App line, both stream grammars, the scrubber's five patterns and the LOGCAT tags it eats, and the open questions (§11). |
| `ios-debuglog-anatomy.md` | **Written 2026-09-07 (SIF-44)** from the owner's real 5.21.27 submission zip plus the Signal iOS 5.21.0.54 source; every claim cites a line of `testdata/ios/debuglog-mock-5.21.27.txt` or a member of that zip. Amended 2026-09-08 for joined reports (§1, §2, task 2i.7), the normalizer's tokens (§8, 5.2i), the build guard on the uncaught-exception handler (§9) and the decisions taken on its §11 questions. |

What the two formats share is the entry: a timestamp, a level, a tag and a message, folded with its continuation lines. Everything above that — sections, threads, versions, processes — is what each reference explains.
