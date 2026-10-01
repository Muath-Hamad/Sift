# Android debug-log anatomy — the owner's build of Signal Android 5.24.7

The Android counterpart of `ios-debuglog-anatomy.md`. Everything here is read off a real export from the owner's device; where a shape was not seen in the sample and is taken from the Signal-Android source instead, it says so. The two platforms share no grammar: nothing below applies to iOS.

## Provenance

- **App.** The owner's app, package `com.example.app`: a build of Signal Android 5.24.7 with a four-part version (`5.24.7.40`, code 9309) and ProGuard applied to the app's own classes. The app's and the company's names, the package id, hostnames, the build host, the signing hash and the base64 text of an update notice are replaced by neutral placeholders (`App Chats`, `Example`, `com.example.app`, `*.example.com`, `buildhost`, `AbCdEfGhIjK`, a base64 sentence) throughout this document and the fixtures, at the owner's request; nothing else is altered. The logging code is Signal-Android tag `v5.24.7` (`app/src/main/java/org/thoughtcrime/securesms/logsubmit/*`, `logging/PersistentLogger.kt`); the fork drops one section (§2).
- **Sample.** One submission zip exported by the app from the owner's Samsung (`SM-G988B`, Android 13) and zipped again on the owner's Mac on 2026-09-08, holding one 814 586-byte log of 5 501 lines and one 88-byte feedback file. The owner keeps the zip.
- **The mock.** `testdata/android/debuglog-mock-5.24.7.40.txt` is that log cut short: every prefix section whole (L1–L463), the LOGCAT banner with its first 200 lines (L464–L664), the three separator blanks, the LOGGER banner with its first 400 lines (L668–L1068), cut on entry boundaries, scrubbed as above and otherwise untouched — 1 068 lines, 102 909 bytes. It is real output, not a complete file; the 2021 hand-written mock it replaces is gone (`docs/DECISIONS.md`, 2026-09-08).
- **Fixtures.** `debuglog-mock-5.24.7.40.gz` is the mock gzipped; `mock-submission.zip` is the mock inside the real folder name with a `Feedback.txt` in the real shape (§1); `synthetic/prefix-rows.txt` is the mock's prefix with the JOBS, FEATURE FLAGS and POWER groups filled from the 5.24.7 grammar (the 2021 mock's bodies, POWER rezoned to `GMT+03:00`) plus a few stream lines naming that job, because the real export leaves all three empty; `synthetic/{crash,anr,blocked,storm-9,storm-12}.txt` carry the failure shapes the sample lacks (§9), under the mock's SYSINFO.
- **Citations.** `mock L12` is a line of the mock. `src:` cites Signal-Android at tag `v5.24.7`. `zip:` cites a member of the owner's zip.

This is not the format of current upstream Signal Android: later versions rename and add sections (`REMOTE CONFIG`, `BADGES`, `SENDER KEY`, …) and changed the LOGGER line. Sift targets the format described here.

## 1. What a submission is

A report is one zip, named after its folder with the characters a file name cannot hold removed:

```
Android_Somethings_Not_Working_a7b9904854094602a4def0f361cc00fd_20260624T124420.zip
  Android_Something's Not Working_a7b99048-5409-4602-a4de-f0f361cc00fd_2026-06-24T12:44:20/
    DebugLogs.txt      814 586 B
    Feedback.txt            88 B
```

- The folder is `Android_<Category>_<UUID>_<yyyy-MM-ddTHH:mm:ss>`; `Category` is the support category the user picked (`Something's Not Working` here, with its apostrophe and spaces) and the stamp is local time. The name holds colons and an apostrophe; a zip extractor that rejects a colon as a drive letter rejects the real export (`ingest.safeMemberPath` refuses only `C:`-style prefixes, `/`, `\` and `..`).
- **`Feedback.txt`** is the user's message in a fixed shape: a banner framed like a section, the category on a `Reason:` line and the free text after a `Comment:` line, in any language (`zip: Feedback.txt`; the fixture's copy is the same shape with a placeholder comment):

  ```
  ======== FEEDBACK =========
  Reason: Something's not working
  Comment:
  Messages arrive late unless I open the app
  ```

  Sift shows it as `Reason — comment` (the owner's choice, 2026-09-08); reason or comment alone stands on its own. The banner is *not* a log section: `android.Sniff` accepts a banner only with a title the format defines (§2), so the file is the message, not a second log. Whether `Feedback.txt` is written when nothing was typed is not known (§11).
- **`DebugLogs.txt`** is the whole log (§2–§6). Nothing else is in the export. The Mac Finder adds `__MACOSX/…/._DebugLogs.txt` and `._Feedback.txt` when a folder is zipped there — AppleDouble metadata, binary, one of them a `.txt` larger than `Feedback.txt`; Sift skips every member under `__MACOSX/`.
- **Times disagree.** The folder is stamped `2026-06-24T12:44:20`, the zip's members are dated 2026-09-08 (the Mac), and the log's own SYSINFO `Time` and every stream line are 2024-10-23. Sift trusts the log's own times only (§7). Why the export folder post-dates the log by twenty months is an open question (§11).

A bare `DebugLogs.txt`, or the same gzipped, is accepted as an upload too; that is Sift's doing, not the app's.

The log is UTF-8 with LF line endings, no CR, no BOM; 30 lines hold a tab (stack frames, §6). Lines run to 2 848 characters (a LOGCAT `performTraversals` dump), so a 1 MB line buffer is ample.

## 2. The prefix: banners, order, spacing

The log is a prefix of titled sections followed by two streams. Every section opens with a banner: `=` decorations, a space, the title, a space, `=` decorations. Titles are padded to the longest title with the decorations, five at least on each side, so the banner's width is the same for every section of one version and differs between versions (`src: SubmitDebugLogRepository.formatTitle`, `MIN_DECORATIONS = 5`). In 5.24.7 the widest title is `BLOCKED THREADS` (15) and every banner is 27 characters:

```
========= SYSINFO =========          mock L1
========== JOBS ===========          mock L31
===== BLOCKED THREADS =====          mock L459
========= LOGCAT ==========          mock L464
========= LOGGER ==========          mock L668
```

Three blank lines follow every section but the last (`SECTION_SPACING = 3`, `src: SubmitDebugLogRepository.getPrefixLogLinesInternal`). Sift's splitter therefore accepts a banner only after three blank lines or at file start, which is what keeps a body line shaped like a banner inside its body (`internal/parse/android/sections.go`). A section's body is the text between its banner and the next banner's blanks; an empty body is a banner alone.

Upstream 5.24.7 writes sixteen sections in this order (`src: SubmitDebugLogRepository.SECTIONS`): `SYSINFO`, `JOBS`, `CONSTRAINTS`, `CAPABILITIES`, `LOCAL METRICS`, `FEATURE FLAGS`, `PIN STATE`, `POWER` (API 28 and up), `NOTIFICATIONS`, `KEY PREFERENCES`, `PERMISSIONS`, `TRACE`, `THREADS`, `BLOCKED THREADS`, `LOGCAT`, `LOGGER`. **The fork writes no `TRACE`** — the sample goes from `PERMISSIONS` (L287) to `THREADS` (L361); upstream's `TRACE` holds a debuglogs.org URL or a `<binary trace data>` placeholder, neither of which the fork uses. Sift keys on titles, never on position, so the missing section costs nothing; `submissions.trace_url` stays empty.

Every section's text is scrubbed before it is written (§8) and split on `\n` into lines; `LOGCAT` and `LOGGER` are treated the same way, which is why the streams carry scrub marks too.

## 3. Section by section

Each section is the `getContent` of one `LogSection` class (`src: logsubmit/LogSection*.java`). Values are `key : value` with the key padded to the longest key of the section; the value keeps its own colons (`mock L12`).

- **SYSINFO** (L2–L27, 26 rows, `src: LogSectionSystemInfo`). `Time` is `System.currentTimeMillis()` when the sections were built — the moment of export, 1729677928403 here, two and a half minutes after the last stream line. `Manufacturer`, `Model`, `Product` are `Build.*` (`samsung`, `SM-G988B`, `z3sxxx`); `Android` is `RELEASE (INCREMENTAL, DISPLAY)`: `13 (G988BXXSLHXG1, TP1A.220624.014.G988BXXSLHXG1)`; `Screen`, `Font Scale`, `ABIs`, `Memory`, `Memclass`, `MemInfo` (four `k: v` pairs in one value), `OS Host` (the build machine), `RecipientId` (`RecipientId::1`, the local id of self — not scrubbed), `UUID` (scrubbed to its last two hex digits, §8), `Censored`, `Play Services`, `FCM`, `BkgRestricted`, `Locale`, `Linked Devices`, `First Version` (9302), `Days Installed` (265), `Build Variant` (`unsetProdRelease`: distribution `unset`, environment `Prod`, variant `Release`), `Emoji Version` (`None`).

  **The App line** is `<label> <versionName> (<CANONICAL_VERSION_CODE>, <manifest apk version>) (<GIT_HASH>) ` with a trailing space (`src: LogSectionSystemInfo.java:78-88`). The label is the app's own display name and may hold spaces; the version is whatever `versionName` the build declares, four parts in the fork:

  ```
  App           : App Chats 5.24.7.40 (9309, 930900) (52cc5a8ef)        mock L26
  ```

  Sift reads the version as the last space-separated token before the parenthesis (`(.+) (\d[\w.]*) \((\d+)`), so a multi-word label and a four-part version both parse: `app_version = 5.24.7.40`, `app_version_code = 9309`. Upstream's `Signal 5.24.7 (927, 92702) (0bc2d68f6)` parses the same way. `Package` is `APPLICATION_ID (signing certificate hash)`: `com.example.app (AbCdEfGhIjK)` (L27).
- **JOBS** (L32–L40, `src: LogSectionJobs` → `JobManager.getDebugInfo()`). Three groups, `-- Jobs`, `-- Constraints`, `-- Dependencies`, each a `None` or rows of `k: v | k: v | …`. **All three are `None` in the sample**: the fork exports with an empty job queue. The row grammar (job `id`, `factoryKey`, `queueKey`, `createTime`, `nextRunAttemptTime`, `runAttempt`, `maxAttempts`, `lifespan`, `isRunning`, `memoryOnly`; constraint `jobSpecId`, `factoryKey`, `memoryOnly`; dependency `jobSpecId`, `dependsOnJobSpecId`) is pinned on `synthetic/prefix-rows.txt` L32–L44.
- **CONSTRAINTS** (L44–L51, 8 rows): `<ConstraintName> : true|false`, whether each job constraint is currently met.
- **CAPABILITIES** (L56–L69): `-- Local` and `-- Global` groups of five rows each; local values are booleans, global ones `SUPPORTED`/`NOT_SUPPORTED`. Stored as `CAPABILITIES/Local`, `CAPABILITIES/Global`.
- **LOCAL METRICS** (L73–L133, `src: LogSectionLocalMetrics`): an indentation tree, an event name at column 0 with `count`, `p50`, `p90`, `p99` at column 2, then each split's name at column 4 with its `p50`, `p90`, `p99` at column 6; two blank lines between events. Three events (`cold-start-other` ×2, `conversation-open` ×6, `group-message-send` ×1) and ten splits in the sample.
- **FEATURE FLAGS** (L136–L145): `-- Memory`, `-- Current Disk`, `-- Pending Disk`, `-- Forced`, each `k : v` rows or `None`. **Three groups are empty and `Forced` is `None`** in the sample — the fork ships no remote flags — so an empty group is a heading followed by a blank line, not a `None`. The row grammar is pinned on `synthetic/prefix-rows.txt` L136–L184.
- **PIN STATE** (L148–L158, 11 rows): `k: v` with a single space, `State: pin_opt_out` first.
- **POWER** (L163–L167, API 28+, `src: LogSectionPower`): `Current bucket`, `Highest bucket`, `Lowest bucket` (`Active`, `Working Set`, …), a blank line, then one history row per bucket change as `Date.toString(): <event>` — `Wed Oct 23 13:02:29 GMT+03:00 2024: Bucket Change: Active`. The date's zone token is the same string as the LOGGER lines' (§7).
- **NOTIFICATIONS** (L172–L269): six `k : v` rows, then a `-- <channel id>` block of eight `k : v` rows per channel (`importance : HIGH (4)`, `hasUserSetSound`, `shouldVibrate`, …). Nine channels in the sample: `locked_status_v2`, `messages_1`, `app_updates`, `backups_v2`, `calls_v3`, `failures`, `join_events`, `other_v3`, `voice_notes`. Stored as `NOTIFICATIONS` and `NOTIFICATIONS/<channel>`.
- **KEY PREFERENCES** (L272–L283, 12 rows): `k : v`; one key is an expression, `self.isRegistered()  : true`.
- **PERMISSIONS** (L288–L357, 70 rows): `<android.permission.NAME>: YES|NO`, every permission the manifest declares.
- **THREADS** (L362–L455, 94 rows, `src: LogSectionThreads`): `[<id>] <name>` for every live thread — `[2] main`, `[9330] Signal Catcher`, `[9370] signal-JobRunner-1`, and OkHttp threads whose names carry a scrubbed host (`[9516] OkHttp https://***.sa:5600/...`, L450). The ids are the ids the LOGGER lines show in their thread column (§5); the numbers are Java thread ids, not Linux tids, so they do not match LOGCAT's `tid`.
- **BLOCKED THREADS** (L460): `None`, or `-- [id] name (BLOCKED)` followed by frames (`src: LogSectionBlockedThreads`); the latter shape is in `synthetic/blocked.txt`.

A section parser that fails on a row records a warning and goes on; the mock parses with none.

### 3.1 What the Device tab reads (task 11.11)

The report's Device tab reads these rows from the stored log with the parser's own section code (`parse/android/device.go`). It stops at the first stream line, because every row is in the prefix. A row the log lacks is left out. A two-state value the format does not name is shown as written, never guessed at.

| Group | Row | From | Warning when |
|---|---|---|---|
| Phone | Model, Android (the build is the `DISPLAY` part), Screen, Font scale, CPU architectures (`ABIs`), Locale | SYSINFO | — |
| Message delivery | Google Play Services, FCM push | SYSINFO `Play Services`, `FCM` | `false`: without FCM the app must hold its own connection open |
| | Background restriction | SYSINFO `BkgRestricted` | `true`: Android stops the app in the background |
| | App standby bucket (the lowest lately as a note) | POWER `Current bucket`, `Lowest bucket` | either is `Rare`, `Restricted` or `Never` |
| | Registered with the server, Account refused by the server | KEY PREFERENCES `Push Registered`, `Unauthorized Received` | not registered; refused |
| | Message notifications, Messages channel | NOTIFICATIONS, and the `messages_<n>` channel's `importance` | off; `LOW (2)` or below |
| | Notification permission | PERMISSIONS `android.permission.POST_NOTIFICATIONS` (Android 13 and later) | `NO` |
| | Network when sent | CONSTRAINTS `NetworkConstraint` | `false` |
| App | Version (build code and commit), Package, Build variant (the servers and the build type), Installed for (first build), Linked devices, Censorship circumvention, Client deprecated | SYSINFO, KEY PREFERENCES `Client Deprecated` | deprecated |
| Memory | Phone memory and how much was free, Low on memory, App memory | SYSINFO `MemInfo` (`lowMemory`), `Memory` | `lowMemory: true` |

The oracle's phone is healthy: no warning.

## 4. LOGCAT

`LOGCAT` is the device's own log buffer, `logcat -d` read line by line (`src: LogSectionLogcat`), in the default `threadtime` format, scrubbed like everything else. It is not Signal's output and can hold anything the system wrote.

```
--------- beginning of main                                                                     mock L465
10-23 13:02:28.499  6572  6572 I com.example.app: Using CollectorTypeCC GC.                     mock L466
10-23 13:02:28.502  6572  6572 E com.example.app: Not starting debugger since process cannot load the jdwp agent.   L467
--------- beginning of system                                                                   mock L588
```

- `MM-dd HH:mm:ss.SSS`, no year, in the device's local time; pid and tid right-aligned in five columns; one level letter `V D I W E F`; the tag; `: `; the message. A tag with spaces is legal and the parser takes the shortest tag before ` *: `.
- `--------- beginning of <buffer>` marks the start of a buffer (`main`, `system`, `crash`); Sift keeps it as an entry of level `M`. Two in the sample.
- **Scrubbed tags.** 58 of the 200 lines carry a scrubbed tag, `V...@...` (L536–L541 and on; recounted 2026-09-19): the tag was `ViewRootImpl@1a2b3c[MainActivity]:` and the scrubber's crude e-mail pattern (§8) ate everything from the `@` to the next space, colon included. 56 of them have no `: ` left anywhere — `V...@... setView = c...@... TM=true`, `V...@...   fl=89812100` — so a threadtime head without a `: ` is not a continuation; its first token is the tag and the rest the message, leading spaces kept (`internal/parse/android/lines.go`, `logcatScrubbedRe`). Before this rule those 56 hung off the entry before them. The other 2 (L553, L638, `V...@... Relayout returned: old=…`) keep a `: ` in the message, so the ordinary grammar reads them with their own time and level but takes `V...@... Relayout returned` as the tag.
- No line in the sample continues another: every line carries the head. Native crash dumps and `chatty` collapses do continue; they are handled as continuations of the line before them and the `F` level marks a fatal entry (`synthetic/crash.txt`).
- Levels in the sample: 118 I, 60 D, 14 W, 4 V, 2 E. The two E lines (L467 the jdwp agent, L609 `BiometricPromptCompat`) are what the "Error line" rule reports.

## 5. LOGGER line grammar

`LOGGER` is Signal's own persistent log, written by `PersistentLogger` and appended after the banner. One line is (`src: logging/PersistentLogger.kt:152`):

```
[${BuildConfig.VERSION_NAME}] [$threadString] ${yyyy-MM-dd HH:mm:ss.SSS zzz} $level $tag: ${Scrubber.scrub(message)}
[5.24.7.37] [main ] 2024-10-23 13:02:28.702 GMT+03:00 I ApplicationContext: onCreate()          mock L669
[5.24.7.37] [9361 ] 2024-10-23 13:02:29.916 GMT+03:00 I p: 	at org.thoughtcrime.securesms.jobmanager.JobRunner.run(JobRunner.java:22)   L844
```

- **Version** in brackets is the `versionName` of the build that wrote the line, not of the build that exported: the file outlives updates. L669–L1016 carry `5.24.7.37`; at L1017 the app starts again (`ApplicationContext: onCreate()`) as `5.24.7.40` and the last 52 lines carry that. Sift interns the version per entry and offers it as a filter.
- **Thread** is `main ` for the main looper, else the Java thread id left-justified in five columns (`String.format("%-5s", Thread.currentThread().id)`, `src: PersistentLogger.getThreadString`); trimmed by Sift and matched against THREADS for a name. Ids above 99 999 would widen the column; none seen.
- **Timestamp** is `SimpleDateFormat("yyyy-MM-dd HH:mm:ss.SSS zzz", Locale.US)` in the device's zone. The zone token is `GMT+03:00` on this device — Java's fallback when the zone has no short name in `Locale.US` — where upstream's Pacific samples read `PDT`. See §7.
- **Level** is one of `V D I W E` (`Log.v/d/i/w/e`); 254 I, 86 D, 33 W in the sample, no E and no V.
- **Tag** is what `Log.tag(Class)` produced: the simple class name, cut to 23 characters — `PassphrasePromptActivit`, `UpdateApkRefreshListene`, `PendingRetryReceiptMana` (L952, and on). **In the fork most tags are one or two ProGuard characters** — `p`, `q`, `e`, `k`, `g7`, `i1`, `o5`, `b5`, `b0`, `h0`, `y5`, `c5` — because `Log.tag` ran on the obfuscated class. The frames in a stack trace name the source file, which is how a tag resolves: `at x3.g7.u(UpdateApkJob.java:3)` says `g7` is `UpdateApkJob`, `at x3.p.m(BaseJob.java:3)` that `p` is `BaseJob` (L841–L842). Classes the fork left readable keep their names: `JobRunner` (57 lines), `IncomingMessageObserver`, `ApplicationContext`, `JobManager`, `KeyCachingService`, `EmojiFiles`, `CallManager`. A one-letter tag is no search term, so the analysis page's "Open at line" link pre-fills the sample's first line instead (`web.searchFor`).
- **Message** is free text after `: `, scrubbed (§8); a tab begins a stack frame (`\tat …`). An empty message is a real line: `[5.24.7.37] [9361 ] … I p: ` closes every trace in the sample (L846, L934, L983).

A LOGGER line that does not match the grammar continues the entry before it (§6). 27 of the 400 lines do.

## 6. Entries and continuations

An entry is one LOGGER line plus the lines that continue it. Three shapes continue in the sample:

- **Stack traces** are logged one frame per line, each frame its own full LOGGER line with the same thread, time, level and tag, the message being `\tat …` (`src: PersistentLogger.kt:137-142` splits the throwable's text on `\n` and writes a line per part). Sift folds them into the line that introduced them when the frames follow within the same thread and tag: L833–L845 (13 lines, `RateLimitException`, level I), L924–L933 (10 lines, `NonSuccessfulResponseCodeException`, level W), L970–L982 (13 lines, the same `RateLimitException` again). The empty `p: ` line after each trace is its own one-line entry, and the `JobRunner` line after that another.
- **Multi-line messages** are written as one LOGGER line whose message holds newlines, so the tail lines have no head at all. The fork's update notice (L779–L785, three times) is one: `I g7: Got descriptor: [930900, 3.6.1, Example is offering an update …` followed by a blank line, three `- …` bullet lines, a blank, and `Example, <base64>]`. An account-attributes dump (L900–L908) is another: `I b5: Calling setAccountAttributes() …` followed by nine indented `Phone number discoverable : true` / `Capabilities:` / `GV2? true` lines. Both fold into the line before them, which is right.
- Frames name the exception chain and the app frames: the chain is the exception class on the first frame-less line (`RateLimitException: [413] Rate limit exceeded: 413`), and the top app frame is the first frame under the app's package — `org.thoughtcrime.securesms.jobmanager.JobRunner.run` in every trace of the sample, because the fork's own job classes are obfuscated (`x3.g7.u`) and only the `jobmanager` package kept its name.

400 LOGGER lines fold into 340 entries (33 frame lines and 27 message-tail lines); 200 LOGCAT lines are 200 entries.

## 7. Timestamps and zone

- LOGGER lines carry a zone token. `GMT+03:00` resolves by itself to +180 minutes; an abbreviation (`PDT`, `EDT`) does not, and Sift then anchors on SYSINFO `Time`, which is UTC epoch milliseconds, against the last LOGGER line (`internal/parse/android/time.go`). The sample resolves to `utc_offset_min = 180` without the anchor: first line 13:02:28.702 +03:00 is `1729677748702`, last 13:02:56.909 is `1729677776909`.
- LOGCAT has no year. Sift takes it from the resolved LOGGER time and treats a LOGCAT date later than the anchor by more than a day as last year's. The same wall-clock instant appears in both streams: LOGCAT `10-23 13:02:28.723` (L494) and LOGGER `2024-10-23 13:02:28.723 GMT+03:00` (L670) are one moment, `1729677748723`.
- POWER history rows are `Date.toString()` in the same zone; Sift reads them as wall time in the log's offset and fixes them once the offset is known. `Wed Oct 23 13:02:29 GMT+03:00 2024` is `1729677749000`.
- SYSINFO `Time` is the export moment, two and a half minutes after the last stream line here; the export folder's stamp is unrelated (§1, §11).

## 8. Scrubbing

Every section and every stream line passes `Scrubber.scrub` before it is written (`src: logsubmit/util/Scrubber.java`; LOGGER lines are scrubbed a second time at write time). Its five patterns, and what they leave:

| Pattern (`src: Scrubber.java`) | Censor | Seen |
|---|---|---|
| E.164 `(\+|%2B)(\d{5,13})(\d{2})` | `*************` keeping the last two digits | not in the sample |
| crude e-mail `\b([^\s/])([^\s/]*@[^\s]+)` | first character + `...@...` | 77 times, all false positives: `ViewRootImpl@1a2b3c[MainActivity]:` → `V...@...` (§4), `t...@...` for a `Toolbar@…` (L513), `c...@...` |
| group ids `__textsecure_group__!…`, `__signal_group__v2__!…` | `...group...`, `...group_v2...` | not in the sample |
| UUID `(JOB::)?([0-9a-f]{8}-…-[0-9a-f]{10})([0-9a-f]{2})` | `********-****-****-****-**********` keeping the last two hex digits; a `JOB::` prefix exempts the id | `UUID : ********-****-****-****-**********f0` (L15); every `JOB::…` id is intact |
| domain `([a-z0-9]+\.)+([a-z0-9\-]*[a-z\-][a-z0-9\-]*)` | `***.` + the last label | `https://***.sa:5600/...` in a thread name (L450), `url=https://ms-***.sa:5601/…` in the 404 message (L925) |

The e-mail pattern is greedy to the next whitespace, which is what breaks LOGCAT tags (§4) and can swallow a trailing colon or bracket anywhere. Not scrubbed: `RecipientId::1` (local ids), thread ids, job ids, file paths under `/storage/emulated/0/Android/data/com.example.app` (L588), the package id, the device model. The scrubber runs on the device; Sift never re-scrubs, and the analyzer turns each censor shape into a token so lines that differ only by a scrubbed value share a signature (`internal/analyze/normalize.go`).

## 9. Errors, exceptions, crashes

- **Retryable exceptions at level I.** A job whose request the server rate-limits logs `Encountered a retryable exception.` at I with the full trace (L833, L970: `RateLimitException: [413] Rate limit exceeded: 413`, thrown from `PushServiceSocket.validateServiceResponse` through `retrieveUpdateDescriptor` to `UpdateApkJob`), then `JobRunner: … Job finished with result RETRY`. The "Exception with stack" rule reports these as low.
- **Failing exceptions at level W.** `Encountered a failing exception.` at W with the trace (L924, `NonSuccessfulResponseCodeException: [404] Response: … url=https://ms-***.sa:5601/bucket/…`, an avatar download), then `W JobRunner: … Job failed.` (L935), which the "Job failed" rule reports. This is the sample's worst event: medium.
- **Lifespan failures.** `W JobRunner: [JOB::…][i1][3] Failing after surpassing its lifespan.` three times (L743, L749, L753), each followed by `W i1: GCM reregistration failed after retry attempt exhaustion!` and `W b5: Failed to update account attributes!`.
- **No crash, ANR or blocked thread** is in the sample: LOGCAT has no `FATAL EXCEPTION`, no `AndroidRuntime`, no `ANR in`; BLOCKED THREADS is `None`. Those shapes are in `synthetic/crash.txt` (a Java crash in LOGCAT under the `AndroidRuntime` tag, level E then F), `synthetic/anr.txt` (`ANR in <package>` with the ActivityManager dump) and `synthetic/blocked.txt` (a BLOCKED THREADS body), written to the 5.24.7 grammar from upstream's shapes, not from this device.
- LOGCAT E lines (L467, L609) are system noise here, reported at medium by the generic error rule and worth muting per signature.

## 10. Other recurring shapes

- **Job lifecycle.** `k: [JOB::<uuid>][<tag>] onSubmit() (Time Since Submission: 1 ms, Lifespan: 3600000 ms, Run Attempt: 1/1)` → `JobRunner: [JOB::<uuid>][<tag>][<n>] Running job. (…)` → `JobRunner: … Job finished with result SUCCESS in 474 ms` or `RETRY` or `Job failed.` — 28 `Running job` and 24 `Job finished` lines in 400. The bracketed tag after the job id is the obfuscated job class (`[g7]` is `UpdateApkJob`), the number the run attempt. The analyzer's tokens (`<job>`, `<dur>`, `<n>`) fold these to fourteen signatures, one per job tag and lifespan.
- **The update descriptor.** `g7: Checking for APK update...` then `Got descriptor: [930900, 3.6.1, <notice text>]` (§6) — the fork ships its own update channel; the descriptor's version code (`930900`) is the manifest apk version of SYSINFO's App line.
- **Websocket.** `IncomingMessageObserver: Making websocket connection....` (18 lines), `WebSocketConnection: [unidentified:…] connect()`; no `SignalWebSocket` disconnect storm in the sample (`synthetic/storm-*.txt` carry that shape).
- **Thread mix.** 86 of the 340 LOGGER entries are on `main`, 83 on `9361` and 30 on `9362` — two job runners; the THREADS section names them `signal-JobRunner-1` … `-4` (L390–L394) only by their own ids, so a thread column of `9361` reads as `signal-JobRunner-1` through THREADS, not through LOGCAT.
- **Prekeys.** `q: Removing signed prekey record: <n> with timestamp: <n>` 22 times in a row (L1040 on) — the largest single signature of the sample.

## 11. Open questions

1. **`TRACE`.** Upstream 5.24.7 writes it (a debuglogs.org URL after upload, or a `<binary trace data>` placeholder); the fork does not. Removed, or only absent when no trace was captured? Sift accepts both.
2. **The export folder's stamp.** `2026-06-24T12:44:20` on a log whose SYSINFO `Time` is 2024-10-23. Does the fork attach a stored, older `DebugLogs.txt` to a later report, or was the device clock wrong? Sift shows the log's own span and the upload time, never the folder stamp.
3. **`Feedback.txt` when nothing is typed.** Is the file omitted, or written with an empty `Comment:`? Both parse; the message is empty either way.
4. **The App line's label.** The sample's label is the fork's display name. Sift's header reads `Signal <version> (<code>)` today; whether it should show the label from the App line instead is the owner's call.
5. **Tags across builds.** ProGuard renames classes per build, so `g7` in 5.24.7.37 need not be `UpdateApkJob` in a later build. Signatures key on level, tag and normalized message; the same message under two tags is two signatures. A mapping file per build would fix this and is not something a log carries.
6. **Zone token.** Every line here reads `GMT+03:00`. A device whose zone has a short name would write that name (`AST`, `EEST`); those resolve only through the SYSINFO anchor, as designed (§7), which is untested on real output.
