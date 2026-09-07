# Format references

Long-form descriptions of each platform's debug-log format, written from real samples. The architecture doc (§6) reproduces the essentials so it is self-contained; these are the complete references.

| File | Status |
|---|---|
| `signal-debuglog-anatomy.md` | **Missing.** Cited by §6.1 and task 0.1; the owner is asked for it in SIF-40. The Android parser is buildable from §6 plus the mock without it. |
| `ios-debuglog-anatomy.md` | **Written 2026-09-07 (SIF-44)** from the owner's real 5.21.27 submission zip plus the Signal iOS 5.21.0.54 source; every claim cites a line of `testdata/ios/debuglog-mock-5.21.27.txt` or a member of that zip. Amended 2026-09-08 for joined reports (§1, §2, task 2i.7), the normalizer's tokens (§8, 5.2i), the build guard on the uncaught-exception handler (§9) and the decisions taken on its §11 questions. |

What the two formats share is the entry: a timestamp, a level, a tag and a message, folded with its continuation lines. Everything above that — sections, threads, versions, processes — is what each reference explains.
