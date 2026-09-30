# iOS debug-log anatomy — the owner's build of Signal iOS 5.21.x

The iOS counterpart of the Android reference. Everything here is read off real device output; nothing is inferred from the Android format, which shares no grammar with this one. Where a shape was not seen in the samples and is taken from source instead, it says so.

## Provenance

- **App.** The owner's app, bundle `com.example.app`: a build of Signal iOS 5.21.x. The app's and the company's names are replaced by neutral placeholders (`com.example.app`, `*.example.com`) throughout this document and in the fixtures — bundle id, hostnames, zip member names — and the description member's text is replaced by a generic sentence, at the owner's request; nothing else is altered. `firstAppVersion: 5.21.11`, `currentAppReleaseVersion: 5.21.27`, build 2 (`mock L8`–`L12`). The logging code is Signal iOS tag `5.21.0.54` (24 Sep 2021) with Signal-Pods `df04141b` (SignalCoreKit) and CocoaLumberjack 3.7.0; the fork replaced the scrubber (§8).
- **Samples.** One submission zip produced by the app on 2026-09-07 from the owner's iPhone (`iPhone18,1`, iOS 26.6.1), holding five log files and one description file, 12 200 log lines in all. The owner keeps the zip; it names internal hosts.
- **The mock.** `testdata/ios/debuglog-mock-5.21.27.txt` is the first 600 lines of the member `com.example.app 2026-09-05--13-26-53-658.log`, cut on a line boundary and otherwise untouched: 578 timestamped lines (491 💛, 44 🧡, 43 ❤️), one 22-line continuation block, one launch. It is real output, not a complete file (see `docs/DECISIONS.md`).
- **Fixtures.** `testdata/ios/debuglog-mock-5.21.27.gz` is the mock gzipped; `testdata/ios/mock-submission.zip` is the mock inside the real folder with the real member names and a generic description text (one log instead of five, §11.1); `testdata/ios/synthetic/uncaught-exception.txt` is mock lines 1–60 followed by a synthetic uncaught-exception block shaped after the source (§9).
- **Citations.** `mock L12` is a line of the mock. `main-09-07 L1724`, `nse L1`, `share L64` cite the other members of the same zip (`com.example.app 2026-09-07--02-22-48-463.log`, `com.example.app.SignalNSE 2026-09-05--13-26-48-346.log`, `com.example.app.shareextension 2026-09-07--10-36-07-198.log`); those are not in the repo. `src:` cites Signal-iOS at tag 5.21.0.54 unless another ref is named.

This is **not** the format of current upstream Signal iOS: since 2023-02 the scrubber emits hashed `…abc` tokens and since 2025-09 the level is a word (`INF💛`). Sift targets the format described here.

## 1. What a submission is

A report is one zip (`PK\x03\x04`), named `iOS_<Category>_<yyyy.MM.dd>_<hh.mm.ss>_<UUID hex>.zip`. Inside, one top-level folder and its members:

```
iOS_Other_2026.09.07 01.36.52_C65C0513-B280-4F0F-83E7-77493B6E79D1/
  message_description_other_2026.09.07 01.36.52_C65C0513-B280-4F0F-83E7-77493B6E79D1.txt   12 B
  com.example.app 2026-09-03--12-07-58-533.log                                                 249 128 B
  com.example.app 2026-09-05--13-26-53-658.log                                                 691 962 B
  com.example.app 2026-09-07--02-22-48-463.log                                                 246 836 B
  com.example.app.shareextension 2026-09-07--10-36-07-198.log                                   70 175 B
  com.example.app.SignalNSE 2026-09-05--13-26-48-346.log                                       596 486 B
```

- The folder is `iOS_<Category>_<local 12-hour time>_<UUID>`; `Category` is the support category the user picked (`Other` here) and recurs in lower case in the description file's name. Member names contain spaces. (`src: Signal/src/util/Pastelog.m:435-466` builds the folder and zips it with `keepParentDirectory:YES`; the fork's `ContactSupportViewController.makeALocalCopyOfLogs` adds the description member, `main-09-07 L1724`.)
- **The description member** is the text the user typed, UTF-8, no trailing newline (12 bytes here). Whether it is omitted or empty when nothing was typed is not known (§11).
- **Log members** carry CocoaLumberjack's stock names: `<bundle id> <yyyy-MM-dd--HH-mm-ss-SSS>.log`, the stamp being the UTC instant the file was opened and equal to its first line's timestamp (`mock L1` = `13:26:53:658`, file stamp `13-26-53-658`). Three processes write logs: the main app (`com.example.app`), the notification service extension (`com.example.app.SignalNSE`) and the share extension (`com.example.app.shareextension`). Up to three files per directory are kept, rolled daily or at 3 MB (`src: SignalMessaging/utils/DebugLogger.m:103-114`); the largest observed is 692 KB spanning 21 hours.
- Member order in the zip is the collector's: main-app files oldest first, then share extension, then NSE.
- There is nothing else: no crash report, no system log, no per-launch file.

A single log file is a plain UTF-8 text stream, LF line endings, no BOM, no tabs, no CR (checked over all five files). Lines run to 7 097 characters (`main-09-05`), so a 1 MB line buffer is ample.

## 2. There are no sections

Unlike Android there is no banner-delimited prefix. A file is one stream of entries from one process, and every launch of that process writes a metadata block (§7) as ordinary info lines. The main-app file for 5 September contains eight launches; the mock contains one (`L1`). What Sift calls "sections" therefore has no iOS counterpart; the launch block is the only structured metadata and it is part of the line stream. Sift records each launch block as a section titled `LAUNCH` (then `LAUNCH 2`, …) with the block's `Key: value` messages as its body — a Sift choice recorded in `docs/DECISIONS.md`, not a feature of the format.

**Joined reports (task 2i.7).** When a zip carried several logs, `log.txt` is their concatenation and every member sits behind a banner line `===== FILE: <member name> =====` written by `ingest`, never by the app. The parser reports each banner as a raw section titled `FILE <member name>` whose body is `Process: <main|NSE|SAE>` and `File: <member name>`; the banner line itself is neither an entry nor a continuation and has no sidecar record. A launch block inside any member still becomes its `LAUNCH n` section.

## 3. Line grammar

Every entry begins with a line of this shape (`mock L1`, `L2`, `L3`):

```
2026/09/05 13:26:53:658  🧡 [AppDelegate.m:205 -[AppDelegate application:didFinishLaunchingWithOptions:]]: application: didFinishLaunchingWithOptions.
2026/09/05 13:26:53:662  💛 [CallManagerGlobal.swift:98 initFieldTrials(_:)]: Initialized field trials with ["RingRTC-AnyAddressPortsKillSwitch": "Enabled", …]
2026/09/05 13:26:53:667  💛 [call_manager.rs:457 ringrtc]: RingRTC v2.36.0
```

```
^(?P<ts>\d{4}/\d\d/\d\d \d\d:\d\d:\d\d:\d{3})  (?P<lvl>\S+) (?P<rest>.*)$
```

| Field | Form | Notes |
|---|---|---|
| `ts` | `yyyy/MM/dd HH:mm:ss:SSS` | Slashes in the date, a **colon** before the milliseconds, always 23 characters. UTC (§4). |
| separator | exactly two spaces | `src: CocoaLumberjack DDFileLogger.m DDLogFileFormatterDefault`: `"%@  %@"`. |
| `lvl` | one emoji, then one space | 💛 info, 🧡 warning, ❤️ error (§5). |
| `rest` | location + message, or message alone | Three forms, below. |

`rest` takes one of three forms; the first covers 98.7 % of the 11 206 timestamped lines in the samples:

1. **Location with colon** — `[File:Line Function]: Message` (`mock L1`). The location ends at the first `]: ` (close bracket, colon, space); the function may itself contain `]`, so the parser must not stop at the first `]`. Message may be empty, in which case the line ends with `]: ` including the trailing space (`mock L24`, 38 such lines in the mock).
2. **Location with a space** — `[Path:Line] Message`, no colon, no function (`mock L428`, four in the mock, 136 in the samples). Only libsignal's Rust logger writes this form: `[rust/protocol/src/sealed_sender.rs:427] deserialized UnidentifiedSenderMessageContent from xxxx-xx-xx-xxx40f.1 with type SenderKey`.
3. **No location** — the message alone (`mock L592`: `Will try to refresh access token from websocket`; 12 lines in the samples).

```
^\[(?P<file>[^\[\]:]+):(?P<line>\d+)(?: (?P<func>.*?))?\](?:: |\s)(?P<msg>.*)$     forms 1 and 2
```

**File** is a base name with extension, `.m` (2 541 lines), `.swift` (8 398) or `.rs` (119), or a relative path for Rust (`rust/protocol/src/sealed_sender.rs`). Characters seen: letters, digits, `_`, `+`, `.`, `/`, `-` (`DeviceTransferService+Restore.swift`, `mock L4`).

**Line** is a decimal source line.

**Function**, when present, is one of:

- Objective-C, `-[Class selector:with:]` or `+[Class selector:]` (`mock L1`, `L5`), optionally followed by `_block_invoke` or `_block_invoke_2` for a block inside the method (`mock L85`). It contains `[`, `]`, `:`, spaces, `+`, `-`.
- Swift, `name(label:label:)` with argument labels (`mock L2`), or a bare identifier for a property or closure context such as `cachedConfig` (`mock L46`), `AnySearchIndexer` (`main-09-07 L315`), `ringrtc` (`mock L3`).
- Absent: `[RemoteConfigManager.swift:369]: Config.SupportedIsEnabled: share = false` (`mock L76`, 12 in the mock).

The longest location seen is 186 characters. `src: Signal-Pods df04141b SignalCoreKit/src/OWSLogs.h` (`OWSLogPrefix`, `__FILE__:__LINE__ __PRETTY_FUNCTION__`) and `src/Logger.swift` (`owsFormatLogMessage`, `#file:#line #function`) produce form 1.

**Message** is free text to end of line: it may contain brackets, colons, quotes, angle-bracket object descriptions (`<SignalServiceAddress phoneNumber: xxxx-xx-xx-xxx9d1, …>`, `mock L99`), JSON-like dictionaries (`mock L2`) and paths (`mock L5`).

There are no marker lines of any kind.

## 4. Timestamps and zone

- Timestamps are **UTC** and carry no zone token. Evidence: CocoaLumberjack's default file formatter uses `timeZoneForSecondsFromGMT:0` (`src: Pods/CocoaLumberjack DDFileLogger.m`); the zip folder stamp `01.36.52` is the device's local 12-hour clock and the zip entries are stamped `13:36` local, while the same moment is `10:36:52` in the log (`main-09-07 L1724`, "About to zip debug logs") — the device was on UTC+3.
- Timestamps never go backwards within a file (0 of 11 206 lines) and files of one process do not overlap; NSE and share-extension files overlap the main-app files in time because they are other processes.
- Nothing in a log states the local zone. The locale (`en_SA`, `mock L18`) hints at a country, not an offset. Consequence for Sift: `utc_offset_min` is 0 and exact; the wall-clock the user saw is not recoverable (§11).
- There is no "submission time" anchor like Android's SYSINFO `Time`; the last line of the newest main-app file is the closest thing (`main-09-07 L1725`).

## 5. Levels

| Emoji | Meaning | Sift level | Seen |
|---|---|---|---|
| 💛 | info | I | 9 454 lines |
| 🧡 | warning | W | 759 |
| ❤️ | error | E | 993 |
| 💚 | debug | D | never — release builds log Info and above (`src: OWSLogs.h`, `ddLogLevel = DDLogLevelInfo` unless `DEBUG`) |
| 💙 | verbose | V | never, same reason |

Note ❤️ is two code points (U+2764 U+FE0F); the others are one. There is no fatal level and no marker level. An emoji outside this set has not been observed and would be a design conversation, not a guess.

## 6. Entries and continuations

An entry is one timestamped line plus every following line that does **not** match the line grammar. The samples contain 38 such blocks, 2 to 64 lines long; all are object descriptions that Cocoa prints across lines:

- HTTP header dumps after `[HTTPUtils.swift:79 buildServiceError(…)]: The server returned an error about the authorization header: URL: GET v1/messages, status: 401, error: …` (`mock L551`, continuation `L552`–`L573`), lines like `    "Content-Length" =     (`, `        49`, `    );`, indented by four or eight spaces.
- A `(types = (` / `    "public.jpeg"` / `)}, itemType: …)` triple in the share extension (`share L64`–`L66`); the last line begins with `)}` — continuation lines can start with any character.

Rules: (1) a line that does not start with the 23-character timestamp and two spaces belongs to the entry before it; (2) there is no fixed-width wrapping — long messages stay on one line (7 097 characters seen); (3) nothing else joins lines: an Objective-C stack trace, when one is logged, arrives as such a block (§9).

## 7. The launch block — device, OS, versions

Every process launch logs, in this order, one info line per key from `AppVersion.m startupLogging` (`mock L8`–`L23`; `src: SignalServiceKit/src/Util/AppVersion.m:110-158`):

```
2026/09/05 13:26:53:670  💛 [AppVersion.m:108 -[AppVersion startupLogging]]: firstAppVersion: 5.21.11
… lastAppVersion: 5.21.27
… currentAppReleaseVersion: 5.21.27
… currentAppBuildVersion: 2
… currentAppVersion4: 5_21_27_2
… lastCompletedLaunchAppVersion: 5.21.27
… lastCompletedLaunchMainAppVersion: 5.21.27
… lastCompletedLaunchSAEAppVersion: 5.21.26
… lastCompletedLaunchNSEAppVersion: 5.21.27
… iOS Version: 26.6.1 (23G83)
… Locale Identifier: en_SA@calendar=gregorian
… Country Code: SA
… Language Code: en
… Device Model: iPhone (iPhone18,1; V53AP)
… Build XCode Version: 2600.2660
… Build Date/Time: Wed Aug 19 12:48:03 UTC 2026
```

Keys the source can emit but the samples never did: `Bundle Name`, `Bundle Display Name`, `WebRTC Commit`, `Build Cocoapods Version` (each conditional in `AppVersion.m`). A parser keys on names, never on position or line numbers (the `AppVersion.m:NNN` numbers are source lines and change with the build).

Value shapes:

- `iOS Version: <major.minor[.patch]> (<build>)` — `26.6.1 (23G83)`, also `26.6 (23G71)` in an older launch (`main-09-03`).
- `Device Model: <UIDevice.model> (<hw.machine>; <hw.model>)` — `iPhone (iPhone18,1; V53AP)`. The middle token identifies the device generation.
- `Locale Identifier` may carry a `@calendar=…` suffix.
- `currentAppVersion4` is the four-part version with underscores; `currentAppReleaseVersion` is the marketing version and `currentAppBuildVersion` the build number.

The block appears at **every** launch, in every process (`nse L6`, `share L2`), so a file with eight launches carries it eight times with the same values unless the app was updated in between (the SAE version lags by one here).

Mapping onto Sift's `submissions` columns, all from the first block in the file:

| Column | Source | Value here |
|---|---|---|
| `manufacturer` | constant | `Apple` |
| `model` | `Device Model`, middle token | `iPhone18,1` |
| `product` | `Device Model`, last token | `V53AP` |
| `os_version` | `iOS Version`, before the parenthesis | `26.6.1` |
| `os_build` | `iOS Version`, in the parenthesis | `23G83` |
| `app_version` | `currentAppReleaseVersion` | `5.21.27` |
| `app_version_code` | `currentAppBuildVersion` | `2` |
| `locale` | `Locale Identifier` | `en_SA@calendar=gregorian` |
| `first_version` | `firstAppVersion` | `5.21.11` — a string; the column is an integer (§11) |
| `package` | not in the log; only the zip member name says `com.example.app` (§11) | — |
| `build_variant`, `days_installed`, `sysinfo_time`, `trace_url` | no counterpart | NULL |

Everything else in the block goes to `kv` rows verbatim.

### 7.1 Other device facts (task 11.3)

Three more lines say something about the device. They are ordinary entries, not part of the launch block; the report's Device tab reads them, with the launch block, from the stored log (`parse/ios/device.go`).

| Line | Location | Seen | Device tab |
|---|---|---|---|
| `This device is not jailbroken` | `[JBDetectionHelper.swift:78 checkJB()]` (`mock L45`, `L319`) | at every launch, 43 times in the real files | *Jailbreak check: Passed*. The check is the fork's own — upstream Signal iOS has no `JBDetectionHelper` — and only the passing message has been seen, so any other message from `checkJB()` is shown verbatim as a failed check, never guessed at. |
| `Database: 33419264, WAL: 12392, SHM: 32768` | `[SDSDatabaseStorage.swift:531 logFileSizes()]` (`mock L33`, `L36`) | around every checkpoint | *Database*: the last measurement, in decimal units. |
| `… (memoryUsage: 56870120` | `[MessageProcessor.swift:290 drainNextBatch()]` (`mock L426`…) | per batch of received messages | *Memory while processing messages*: the highest. |
| `pid: 2867, memoryUsage: 4850416 {…}` | `[NSEEnvironment.swift:157 …]` (`nse L1`) | at the notification extension's start | *Notification extension at start*: the highest. |

`Device Model`'s machine identifier (`iPhone18,1`) is named from a table of Apple's identifiers for the iPhone 11 on (`ModelName`); an identifier the table does not know is shown as the log wrote it.

## 8. Scrubbing

The fork's scrubber differs from upstream 5.21 (`src: SignalMessaging/utils/OWSScrubbingLogFormatter.m` writes `[ REDACTED_UUID:… ]`, `[ REDACTED_PHONE_NUMBER:xxx123 ]`); **none of those tokens appear** in the samples. What appears, over 12 200 lines:

| Shape | Regex | Count | Example |
|---|---|---|---|
| UUID, ACI, recipient id, container path component | `xxxx-xx-xx-xxx[0-9A-Fa-f]{3}` | 4 243 | `phoneNumber: xxxx-xx-xx-xxx9d1` (`mock L99`); `/Containers/Shared/AppGroup/xxxx-xx-xx-xxx402/transfer` (`mock L5`) |
| hex digest, key, profile key | `…[0-9a-f]{3}` | 1 443 | `GET v1/profile/xxxx-xx-xx-xxx1fd/…03b` (`mock L176`) |
| base64 key or group id | `…[A-Za-z0-9+/]{2,6}=+`, group ids prefixed `g` | 15 | `g…8Lc=` (`mock L586`) |
| binary data | `<[0-9a-f]{2}…>` | 45 | `<12…>` inside the header dump at `mock L551` |
| IPv4 address — and any dotted number | `x\.x\.x\.\d+` | 34 | `lastAppVersion: Optional("x.x.x.2")` (`mock L238`): the rule also eats app versions |
| push token | `\[ READACTED \d+\.\.\.\d+ \]` (sic) | 42 | `pushToken: [ READACTED 23...23 ]` (`mock L133`) |

In this fork "phone numbers" are UUID-shaped identifiers, so they scrub to the UUID shape; no `+E.164` number, raw UUID, raw IPv4, email or hex run of 14+ characters survives anywhere in the samples. Sift must never try to reverse these. Since task 5.2i the normalizer turns each shape into a token (`<uuid>`, `<key>`, `<hex>`, `<data>`, `<dotted>`, `<token>`; `03-system-architecture.md` §8.1 step 1), so lines that differ only by a scrubbed value share one signature.

## 9. Errors, assertions, crashes

- ❤️ lines are ordinary error logs, one line each, most often `[FullTextSearchFinder.swift:599 AnySearchIndexer]: unexpected unparseable recipientId: xxxx-xx-xx-xxx…` (`main-09-07 L315`, 600+ across the samples), `[RemoteConfigManager.swift:578 cachedConfig]: CachedConfig not yet set.` (`mock L46`) and `[TracingManager.swift:28 …]: Couldn't find the tracer while creating new Span`.
- **Assertion failures** are `❤️ [SSKProto.swift:354 setSourceE164(_:)]: Assertion failed.` (`mock L430`, `L445`, `L457`, `L469`): `owsFailDebug` in a release build logs one line and continues; no stack follows. 118 across the samples, all from `SSKProto` e164 setters.
- **Uncaught Objective-C exceptions** — *from source, not observed*: `Signal/src/AppDelegate.m:83-91` defines `uncaughtExceptionHandler` and `:137-138` installs it, both under `#if TESTABLE_BUILD`, so a release build logs nothing for an uncaught exception and only a testable build logs five ❤️ lines from `[AppDelegate.m:NN uncaughtExceptionHandler]` — `exception: <exception description>`, `name: <NSExceptionName>`, `reason: <text>`, `userInfo: (null)` and `callStackSymbols: (` followed by the array as a continuation block, one frame per line such as `    "0   CoreFoundation                      0x00000001 __exceptionPreprocess + 164",` and a closing `)` — then flushes. The file ends there; the next launch starts a new block (§7). `Signal/src/ViewControllers/ConversationView/ConversationCollectionView.m:132` logs a caught one as `Exception stack: (…).`.
- **Fatal assertions** (`owsFail`, not the `Debug` variant) log the same one ❤️ line as `owsFailDebug` through `OWSCFailDebug` and then exit (`SwiftExit`, Signal-Pods df04141b `SignalCoreKit/src/OWSAsserts.h:129-135`), so a fatal assertion looks like a debug one followed by the end of the file; no stack is written.
- **Events the mock yields** (rules of `03-system-architecture.md` §8.2, task 5.3i): 43 `error` events, one per ❤️ line (36 `unexpected unparseable recipientId`, 4 `Assertion failed.`, 2 `CachedConfig not yet set.`, 1 `Couldn't find the tracer`), and 4 `Assertion failed` rule events on `L430`, `L445`, `L457`, `L469`; the one `Websocket did fail` (`L590`) is under the storm threshold; no crash, no exception; `worst_severity` medium. The synthetic fixture adds one `crash` (critical, lines 61–88) that is also an `exception`.
- **Native crashes, hangs and watchdog kills leave nothing in the log.** A file that ends mid-session followed by a launch is the only trace, and a normal backgrounding looks the same. There is no `FATAL` line and no ANR equivalent (§11).

## 10. Other recurring shapes

Useful for rules and for recognising the log at a glance:

- Launch: `🧡 [AppDelegate.m:205 -[AppDelegate application:didFinishLaunchingWithOptions:]]: application: didFinishLaunchingWithOptions.` (`mock L1`) is the first line of every main-app launch; NSE files start with `[NSEEnvironment.swift:157 …]: pid: 2867, memoryUsage: 4850416 {xxxx-xx-xx-xxxBD8}` (`nse L1`), share-extension files with `[ShareViewController.swift:50 loadView()]: ` (`share L1`).
- NSE lines may end with ` {xxxx-xx-xx-xxxHHH}` (962 of 3 574 NSE lines): a scrubbed per-launch id appended by the extension's logger, not a thread.
- Timing: `[Bench.swift:65 Bench(title:…)]: [Bench] title: Slow device transfer service launch, duration: 12.69ms` (`mock L6`).
- Network: `[OWSWebSocket.swift:…]: [identified]: closed -> connecting` state changes; `[HTTPUtils.swift:79 …]: The server returned an error about the authorization header: URL: <method> <path>, status: <code>, error: …` followed by the header dump (§6).
- Export: `[ContactSupportViewController.swift:302 makeALocalCopyOfLogs(descriptionField:selectedFilter:)]: About to zip debug logs` (`main-09-07 L1724`) is the last thing the newest main-app file says.

## 11. Open questions

Undecidable from the samples or unsettled by the architecture; each needs an owner decision before the task that depends on it.

1. **Several logs per zip** — *decided 2026-09-08 (task 2i.7)*: the iOS registration says `MultiLog`, so `ingest` keeps every log member in archive order and writes them into one `log.txt`, each behind a `===== FILE: <member> =====` banner; the parser turns each banner into a `FILE <member>` section (kv rows `Process`, `File`) and stamps the process — `main`, `NSE` for `<bundle>.SignalNSE …`, `SAE` for `<bundle>.shareextension …` — into every following entry's thread. Members are recorded in `submission_logs`; a one-log zip is unchanged. Open: whether the three rolled main-app files should instead be shown as one process timeline.
2. **Description member when empty.** Not known whether the `.txt` is absent or zero-length when the user typed nothing.
3. **Local time zone** is not in the log (§4). Proposal: store `utc_offset_min = 0`, show times as UTC, and not flag it as unresolved, since the instants are exact.
4. **`package`** is only recoverable from the zip member name, which the parser never sees (`ingest` hands it a reader). Proposal: leave NULL, or let `ingest` pass member names through a neutral hook.
5. **`first_version`** is a dotted string; the column is an integer built for Android's build number. Proposal: NULL in the column, string in `kv`.
6. **Tag and thread.** The format has no tag and no thread. Proposal: `tag` = the location's file base name without extension (`AppDelegate`, `OWSWebSocket`, `sealed_sender`), empty for form 3; `thread` empty. Both shape signatures, so this is a design conversation. *Since 2i.7 the thread of an entry from a joined zip is its process (`main`, `NSE`, `SAE`); a lone file still has none.*
7. **Scrubbing tokens versus the normalizer** — *decided 2026-09-08 (task 5.2i)*: the six shapes of §8 are tokens in the shared normalizer, platform-neutral because no Android line carries them by accident; the Android oracle's signatures are unchanged.
8. **Crash, hang and watchdog shapes** are from source, not samples (§9); the synthetic fixtures for them must be labelled as such, and the hang rule has nothing to match.
9. **Emoji outside 💛🧡❤️💚💙** and lines in form 2 or 3: how to level and tag them.
10. **Roll size** in the fork (upstream 5.21 rolls at 3 MB and keeps three files): the largest sample is 692 KB, so unverified.
11. **The app's binary image name** in call-stack frames (what `SIFT_IOS_APP_PREFIX` should default to) is unknown: no sample logged a stack. The synthetic fixture assumes `App`. *Since task 2i.8 the parser takes the first frame whose image is not Apple's when the prefix is unset or unmatched, so the name only refines the answer; the owner sets it in the instance's `.env`, never in the repo — and leaves it unset until the first real uncaught exception arrives (decision of 2026-09-19). To check which frame was chosen, open `/analysis` and that exception's signature page: the signature ends `@ <top_app_frame>`. The Events tab shows the event's summary, not the frame.*
