# Sift

Sift is a self-hosted workbench for the debug logs a privacy-first messaging app's users send in, from its Android and iOS builds alike. Drop in one report or a hundred; each is parsed, its crashes and errors are flagged, and across reports Sift shows which problems recur, how many devices they hit, and which app version introduced them — all on your own machine, with no network access required and no byte leaving your building. One Go binary, one SQLite file, one container; the two platforms share every screen.

## Run

```sh
cp .env.example .env        # set SIFT_ADMIN_PASSWORD
docker compose up           # then open http://localhost:8080
```

From source: `make build && SIFT_ADMIN_PASSWORD=… ./bin/sift` (or `make run` with a `.env`). The service refuses to start without a password and says so. Data lives under `SIFT_DATA_DIR` (`/data` in the container, a named volume in compose): `app.db` and one directory per submission under `files/`.

## What you upload

Drop files on the home page, or pick them; twenty at once is fine. Sift looks at the bytes, never at the file name, and accepts a zip, a gzip or a plain text log.

| Platform | What the app exports | What Sift makes of it |
|---|---|---|
| Android | The zip from *Submit debug log*: a folder holding `DebugLogs.txt` — one log with its `SYSINFO`, `JOBS`, `LOCAL METRICS`, `THREADS`, `LOGGER` and `LOGCAT` sections — and `Feedback.txt`, the reason the user picked and the comment they typed. A bare log or a gzip works too, and a zip made in the Finder with its `__MACOSX` copies is fine. | One submission. The header card reads the device, OS, app version and build from `SYSINFO` and quotes the feedback as "reason — comment"; the Logcat, Jobs and Metrics tabs come from those sections. |
| iOS | The zip from *Share debug log*: a folder holding up to five logs — the rolled main-app files, the share extension's, the notification extension's — and a `message_description_…txt` with the user's text. A single `.log` works too. | One submission holding every log, each behind a `===== FILE: … =====` line in `log.txt`. The header card reads the device, iOS version and app version from the first launch block; the Thread filter separates `main`, `NSE` and `SAE`; there is no Logcat, Jobs or Metrics tab because the format has none of that. |

A log Sift has seen before — on its own or inside an earlier report — is not stored twice. A whole duplicate is refused with a link to the submission that holds it; a report with some new logs is stored from those, and the row says which logs were skipped and where they live.

Two fixtures show the shape of each: `testdata/android/mock-submission.zip` and `testdata/ios/mock-submission.zip`. Upload both and you get a Samsung on Android 13 and an iPhone on iOS 26.6.1, side by side on the same list, timeline and analysis page. Both are real exports, cut short and scrubbed. `docs/reference/` describes each format line by line.

## What Sift finds

Every entry gets a signature (its message with ids, numbers and scrubbed values replaced by tokens), so the analysis page can say how often a problem recurs, on how many devices, and from which version. On top of that, built-in rules turn the shapes that matter into events with a severity: crashes, ANRs and blocked threads on Android; uncaught exceptions, assertion failures, decryption and message-processing failures and websocket storms on iOS; exceptions with a stack and error lines on both. Each rule only ever runs on its own platform's logs. The Rules page lets you switch a built-in off, clone it, or add your own; *Apply to existing submissions* rescans.

## Environment

One binary, one container, one database, whichever platforms the reports come from.

| Variable | Default | Meaning |
|---|---|---|
| `SIFT_PORT` | `8080` | Listen port |
| `SIFT_BIND` | `0.0.0.0` | Listen address |
| `SIFT_DATA_DIR` | `/data` | Database + files |
| `SIFT_ADMIN_PASSWORD` | *(required)* | Plain password or `bcrypt:` prefixed hash |
| `SIFT_VIEWER_ACCESS` | `admin` | Who may read: `admin` (everything behind the admin login), `open` (anyone who reaches the service reads; the admin signs in to change anything), `password` (viewers sign in with the viewer password) |
| `SIFT_VIEWER_PASSWORD` | *(unset)* | The viewer password when `SIFT_VIEWER_ACCESS=password`; plain or `bcrypt:` prefixed, and not the admin's |
| `SIFT_SESSION_TTL` | `720h` | Cookie lifetime |
| `SIFT_COOKIE_SECURE` | `false` | Set `Secure` on the session cookie |
| `SIFT_MAX_UPLOAD_MB` | `64` | Per-file upload cap |
| `SIFT_PARSE_WORKERS` | `2` | Concurrent parse jobs |
| `SIFT_LOG_LEVEL` | `info` | slog level |
| `SIFT_APP_PACKAGE_PREFIX` | `org.thoughtcrime.securesms` | Android: first stack frame under this package prefix is the app frame in an exception's signature |
| `SIFT_IOS_APP_PREFIX` | *(unset)* | iOS: same role, the app executable's name as it appears in stack frames; unset, the first frame outside Apple's images stands in |

## Who can see what

There are two kinds of visitor. The **admin** signs in with `SIFT_ADMIN_PASSWORD` and can do everything: upload, delete, rescan, dismiss events, mute signatures, edit rules, read the settings. A **viewer** can read everything a report has to say — the list, the timeline, every submission page and tab, the search, the download, the analysis and signature pages — and change nothing; the page shows no upload box, no Delete, no Rescan, no Rules or Settings, and a *Sign in* link for the admin. `SIFT_VIEWER_ACCESS` decides who counts as a viewer: nobody (`admin`, the default: every page needs the admin login), anyone who reaches the service (`open`, for a trusted network), or whoever knows `SIFT_VIEWER_PASSWORD` (`password`; the admin password works on the same sign-in page and opens everything). Whatever the mode, a write without the admin's session is refused.

Sign-in attempts are limited per client address: five wrong passwords lock that address out for 15 minutes. Sift sees the address the connection comes from and deliberately ignores `X-Forwarded-For`, so behind NAT, a reverse proxy or Docker Desktop's port forwarding every visitor arrives from one address and shares one allowance — five wrong passwords from anyone lock everyone, the admin included, out for 15 minutes. Wait it out, or restart the service to clear it.

## Operating it

- **Back up**: stop the service and copy `SIFT_DATA_DIR` whole — `app.db` with its `-wal` and `-shm` files, and `files/`. That is everything.
- **Restore**: put the copy back under the same path and start. Nothing else is configured anywhere.
- **Delete**: a submission from its page (*Delete* removes its rows and its files), or everything by removing the data directory.
- **Upgrade**: pull or rebuild the image and restart. Schema migrations apply at start and are append-only, so an older `app.db` is carried forward; any built-in rule a release adds is seeded at start (by name, so one you switched off stays off). If a release changed how signatures are computed, press *Rescan all* on the Settings page once. *Rebuild missing indexes* there repairs a submission whose sidecar index went missing.
- **Watch**: the Settings page shows the configuration the service is running with, the storage it uses and the version.

## Working on it

`docs/02-agent-instructions.md` is the build contract; `docs/04-tasks.md` is the ordered plan; the queue is in Linear, and every piece of work is an issue there before it starts. `make build test lint` must pass before anything is done — `make test` also fails when a package's test coverage drops under its floor — and `make e2e` drives the real UI in a headless browser. Pull `main` before you branch; ship tests with every change.
