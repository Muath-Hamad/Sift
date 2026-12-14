<p align="center"><img src="internal/web/static/logo.svg" width="96" height="96" alt="Sift's logo: a beetle drawn from log lines"></p>

# Sift

Sift is a self-hosted workbench for the debug logs a privacy-first messaging app's users send in, from its Android and iOS builds alike. Drop in one report or a hundred; each is parsed, its crashes and errors are flagged, and across reports Sift shows which problems recur, how many devices they hit, and which app version introduced them — all on your own machine, with no network access required and no byte leaving your building. One Go binary, one SQLite file, one container; the two platforms share every screen.

## Run

```sh
cp .env.example .env        # set SIFT_ADMIN_PASSWORD
docker compose up           # then open http://localhost:8080
```

To publish on another host port, set `SIFT_PORT` in `.env` (say `9401`, then open `http://localhost:9401`); compose maps it to 8080 inside the container, where Sift always listens.

From source: `make build && SIFT_ADMIN_PASSWORD=… ./bin/sift` (or `make run` with a `.env`). The service refuses to start without a password and says so. Data lives under `SIFT_DATA_DIR` (`/data` in the container, a named volume in compose): `app.db` and one directory per submission under `files/`.

## What you upload

Drop files on the home page, or pick them; twenty at once is fine. Sift looks at the bytes, never at the file name, and accepts a zip, a gzip or a plain text log.

| Platform | What the app exports | What Sift makes of it |
|---|---|---|
| Android | The zip from *Submit debug log*: a folder holding `DebugLogs.txt` — one log with its `SYSINFO`, `JOBS`, `LOCAL METRICS`, `THREADS`, `LOGGER` and `LOGCAT` sections — and `Feedback.txt`, the reason the user picked and the comment they typed. A bare log or a gzip works too, and a zip made in the Finder with its `__MACOSX` copies is fine. | One submission. The header card reads the device, OS, app version and build from `SYSINFO` and quotes the feedback as "reason — comment"; the list's *Reason* filter narrows to one reason. The Logcat, Jobs and Metrics tabs come from those sections. The Device tab says what the log knows about the phone and what decides whether messages reach it: FCM, the background restriction, the standby bucket, notifications. A warning marks each one that delays messages. |
| iOS | The zip from *Share debug log*: a folder holding up to five logs — the rolled main-app files, the share extension's, the notification extension's — and a `message_description_…txt` with the user's text. A single `.log` works too. | One submission holding every log, each behind a `===== FILE: … =====` line in `log.txt`. The header card reads the device, iOS version and app version from the first launch block; the Thread filter separates `main`, `NSE` and `SAE`; when the zip held several logs, the Log tab has a tab for each, named for what wrote it and when it starts — *Main app · Sep 4 09:12*, *Notifications · …*, *Share extension · …* — and All files, each tab a log of its own down to its search, filters and events, and with one log there are no tabs; there is no Logcat, Jobs or Metrics tab because the format has none of that. The Device tab names the phone (the log's `iPhone18,1` is an iPhone 17 Pro) and says what the log knows about it: iOS, locale, the app's versions and build, the jailbreak check, the database size and the memory in use. |

When a log's lines carry more than one app version, the header says it *spans an update* and links the first line each newer version wrote; a report uploaded before this release says so after *Rescan all*.

**The best way to upload:** the zip the app makes, as it is — `Android_…zip` from *Submit debug log*, `iOS_…zip` from *Share debug log* — one zip per report, up to twenty dropped together. No need to unzip, zip again or rename anything; *What to upload, and how* on the upload panel says the same.

**When an upload is refused**, the row says what the file was and what to upload instead (task 11.7):

| What arrived | What Sift says | What to do |
|---|---|---|
| A screenshot, photo, screen recording, PDF or Word file | "This file is a PNG image, not a debug log." (a JPEG photo, a HEIC photo, a video, a PDF document, a Word document…) | Upload the zip the app makes. |
| Another kind of archive | "This file is a 7z archive, not a debug log." (RAR, 7z, xz, bzip2, tar, tar.gz) | Upload the app's zip as it is; do not repack it. |
| A password-protected zip | "This zip is password-protected, so Sift cannot read it." | Upload the app's zip, which has no password. |
| Several reports packed into one zip | "This zip holds 3 zips — several reports packed together." or "This zip holds 2 Android debug logs — several reports packed together." | Upload each report's zip on its own; select them all at once. |
| The app's zip zipped again | Nothing: Sift opens the inner zip and reads it. | — |
| `Feedback.txt` on its own, taken out of its zip | "This is the message the app writes beside the log (Feedback.txt), without the log." | Upload the whole zip the app makes. |
| `adb logcat` output | "This is Android's system log (logcat), not the app's debug log." | Send the debug log from the app instead. |
| An empty file, or text that is not a log | "The file is empty." / "This text file is not an Android or iOS debug log." | Export the debug log again. |
| A folder | "This is a folder. Upload the zip the app made for the report…" (said by the browser, nothing is sent) | Upload the zip, or zip the folder. |
| A damaged zip or `.gz` | "…is damaged or cut short. Export the report again and upload it." | Export again. |

Every sentence ends with the fix: *In the app, send the debug log (Submit debug log on Android, Share debug log on iOS) and upload the zip it makes, as it is.*

**A report without a log is kept.** The app's support form can send the tester's message alone, with no debug log: a zip holding just `Feedback.txt` (Android) or `message_description_…txt` (iOS). Sift keeps it as a *message only* report — the message, the platform, when it arrived — with nothing to parse. The list keeps these apart: by default it shows the reports with logs, and its *Kind* filter shows *messages only* or both. An import counts them in its summary ("5 added (3 message only)"), and fetching the same report again reads "already here".

A log Sift has seen before — on its own or inside an earlier report — is not stored twice. A whole duplicate is refused with a link to the submission that holds it; a report with some new logs is stored from those, and the row says which logs were skipped and where they live.

Two fixtures show the shape of each: `testdata/android/mock-submission.zip` and `testdata/ios/mock-submission.zip`. Upload both and you get a Samsung on Android 13 and an iPhone on iOS 26.6.1, side by side on the same list, timeline and analysis page. Both are real exports, cut short and scrubbed. `docs/reference/` describes each format line by line.

## What Sift finds

Every entry gets a signature (its message with ids, numbers and scrubbed values replaced by tokens), so the analysis page can say how often a problem recurs, on how many devices, and from which version. On top of that, built-in rules turn the shapes that matter into events with a severity: crashes, ANRs, blocked threads, jobs that outlive their lifespan, push registration that fails for good and websocket reconnect churn on Android; uncaught exceptions, assertion failures, decryption and message-processing failures and websocket storms on iOS; exceptions with a stack and error lines on both. Two lines Android itself writes at E in every healthy app — the debugger notice at start-up and a biometric prompt closed early — are not errors. Each rule only ever runs on its own platform's logs. The Rules page lets you switch a built-in off, clone it, or add your own, and a rule can name messages it leaves alone (*Except messages*); *Apply to existing submissions* rescans.

An obfuscated Android build logs under short class names such as `g7`. Where a report's stack frames name the source file behind one (`at x3.g7.u(UpdateApkJob.java:3)`), the viewer shows it beside the tag, `g7 (UpdateApkJob)`, and the analysis pages do when every report behind a row agrees. Single letters are never named, because a build reuses them in every package. Reports already on file learn their names at their next rescan (*Rescan all* on Settings).

With the build's mapping the names are exact. On the **Mappings** tab (beside Settings), upload the `mapping.txt` the release build wrote (`app/build/outputs/mapping/<variant>/mapping.txt`; plain, gzipped or zipped) for the app version its logs carry — the version every LOGGER line starts with. The tab lists the versions your reports carry and starts on the newest with no mapping; a version in the file's name is picked for you. Every report with lines of that version is translated at once, and every report uploaded later as it arrives: stack frames (`at org.thoughtcrime.securesms.jobs.UpdateApkJob.onRun(UpdateApkJob.java:113)`), class names in messages, tags and the prefix sections, each version's lines with that version's mapping. Letters several classes share, like a single `p`, are named only on a line whose own stack says which class it is. The log on disk is never changed: in a report, **Names** (or `n`) switches between the source's names and the letters the log wrote, filters keep working on the letters, and search finds a line by either. A new mapping for a version replaces the old one; deleting it puts the logs back as written. Events and signatures keep the names the log wrote.

A rescan — *Apply to existing submissions* on the Rules page, *Rescan all* on Settings, or *Rescan* on one submission — re-creates that submission's events: dismissals and their notes are cleared, so a dismissed event comes back undismissed. Mutes stay, because a mute belongs to the signature, not the event. Each of the three buttons says so beside it.

## Finding your way

- **Ctrl+K** (⌘K on a Mac), or *Search or jump to…* in the top bar, opens the command palette on any page: type part of a device, a version, a user's message or a problem and open it. The pages, *Upload reports*, the keyboard help and the themes are there too.
- **Hide the noise.** A log that repeats the same harmless line hundreds of times: hover the row and press its eye (or press `h` on it) to hide every line like it — the same message, whatever its ids and numbers — or everything under its tag, or show that line's kind alone. Hidden lines show as chips you can bring back.
- **Filters say what they do.** Beside a log, the *Filters* panel lists every level, tag, thread and version with how many entries each would show; a click filters and *Clear* resets. Point at a row (or tab to it) for *Only*, which shows just that value, and *Hide*, which shows everything but it. Above the list and the analysis page, *Filtered by* shows each filter as a chip you can remove, and *Clear all* removes them all.
- **Sort by any column.** Click a column's name to sort the table by it, the most first — the newest, the longest, the worst; a name A to Z — and click it again for the other way round. On the list and the recurring problems the address keeps the sort, so it stays as you filter, turn the page and reload.
- **The analysis numbers open what they count.** The ⓘ beside each number at the top of *Analysis* says what it counts; click the number for the reports behind it — every crash, error or exception, report by report — and *Go to line* opens the report on that line.
- **Themes**: light, dark, high contrast, or the system's, from the button beside *Log out*. The choice stays in that browser.
- **Phones** work: the list becomes cards and a report scrolls, the log keeping a screenful.
- Every page says under its title what it is for, and *How it works* beside it explains the rest — what a rule is, what a signature is, what each tab shows.
- In the log viewer, `?` lists its keys.

## Environment

One binary, one container, one database, whichever platforms the reports come from.

| Variable | Default | Meaning |
|---|---|---|
| `SIFT_PORT` | `8080` | Run directly: the listen port. Under compose: the port on the host; inside the container Sift always listens on 8080, whatever `.env` says |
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
| `SIFT_APP_NAME` | `Signal` | The app's name in each report's header, before its version: `Signal 5.24.7.40 (9309)` |
| `SIFT_APP_PACKAGE_PREFIX` | `org.thoughtcrime.securesms` | Android: first stack frame under this package prefix is the app frame in an exception's signature |
| `SIFT_IOS_APP_PREFIX` | *(unset)* | iOS: same role, the app executable's name as it appears in stack frames; unset, the first frame outside Apple's images stands in |
| `SIFT_MINIO_COMMAND` | *(unset)* | The command that fetches debug logs from MinIO for the admin's **Import from MinIO**; unset, there is no import. See [Import from MinIO](#import-from-minio) |
| `SIFT_MINIO_TIMEOUT` | `10m` | How long one import's command may run before Sift stops it |

**Changing the app's name.** Each report's header reads like `samsung SM-G988B · Android 13 · Signal 5.24.7.40 (9309)`. To show your own app's name instead of "Signal", set `SIFT_APP_NAME` in `.env` and restart (`docker compose up -d`, or `make run` again):

```sh
SIFT_APP_NAME='App Chats'   # single quotes when the name has a space
```

Leave it unset for "Signal". The Settings page shows the name in use.

## Import from MinIO

Besides uploading, the admin can pull the debug logs the app sent to your MinIO. Press **Import from MinIO** on the Submissions page, then pick *Last day*, *Last 7 days*, *Last 30 days*, or two dates. Sift runs one command you choose, which copies the logs uploaded in those days into an empty folder. Sift then reads each file the way it reads an upload: the same checks, the same sentences, and a report already here is skipped. One import runs at a time; the panel follows it, and the list shows what it added.

This is the one time Sift reaches the network, and only through your command, when the admin presses Import. The owners agreed to this exception; every other part of Sift stays offline.

**The command** is `SIFT_MINIO_COMMAND` in `.env`. Change it there and restart (`docker compose up -d`, or `make run` again). The import panel and the Settings page show the command in use. With the MinIO client, `mc`:

```sh
SIFT_MINIO_COMMAND='mc cp --recursive --newer-than "$SIFT_NEWER_THAN" --older-than "$SIFT_OLDER_THAN" minio/debuglogs/ "$SIFT_IMPORT_DIR/"'
MC_HOST_minio='https://ACCESS_KEY:SECRET_KEY@minio.example.com'
```

Put your own alias, bucket and folder in place of `minio/debuglogs/` (`<alias>/<bucket>/<folder>/`). `MC_HOST_minio` gives `mc` the server and the keys for the alias `minio` without a settings file; the alias in the command is the name after `MC_HOST_`. Keep both values in single quotes, so nothing in them is expanded before Sift reads them. The Settings page hides a `user:password@` in the command; keys in `MC_HOST_…` never show.

What Sift gives the command, as environment variables:

| Variable | Example | What it is |
|---|---|---|
| `$SIFT_IMPORT_DIR` | `/data/tmp/import-123` | An empty folder: copy the logs here. Sift also starts the command in it. |
| `$SIFT_FROM`, `$SIFT_TO` | `2026-09-25T00:00:00Z` | The range in UTC; `SIFT_TO` itself is not included |
| `$SIFT_FROM_DATE`, `$SIFT_TO_DATE` | `2026-09-25`, `2026-10-01` | The first and the last day, both included |
| `$SIFT_NEWER_THAN`, `$SIFT_OLDER_THAN` | `7d`, `0s` | The range as `mc` durations counted back from now, for `--newer-than` and `--older-than` |

**How Sift runs it.** The command is one line of words, not a shell script. Sift splits it at spaces, honours `'single'` and `"double"` quotes and `\`, and fills in `$NAME` and `${NAME}` from the variables above and from its own environment, so it also runs in Sift's Docker image, which has no shell. There are no pipes, `&&`, `>` or `*`. If the fetch needs them, put it in a script and make the command `sh /path/to/fetch.sh`, on a system that has `sh`. The command gets Sift's environment without Sift's passwords, so whatever you set in `.env` for it, such as `MC_HOST_…`, reaches it.

Other commands work as long as they leave the files in `$SIFT_IMPORT_DIR`: `mc mirror --newer-than "$SIFT_NEWER_THAN" minio/debuglogs/ "$SIFT_IMPORT_DIR/"`, or a script of your own. Folders inside it are fine; hidden files and `__MACOSX` are ignored. Each file must be a report as the app makes it (`Android_…zip`, `iOS_…zip`, or a `.txt` or `.gz` log), and one import reads at most 500 files.

**Try it by hand first**, with the same variables:

```sh
mkdir -p /tmp/try
SIFT_IMPORT_DIR=/tmp/try SIFT_NEWER_THAN=7d SIFT_OLDER_THAN=0s \
  sh -c 'mc cp --recursive --newer-than "$SIFT_NEWER_THAN" --older-than "$SIFT_OLDER_THAN" minio/debuglogs/ "$SIFT_IMPORT_DIR/"'
ls -R /tmp/try
```

**Where `mc` must be.** The command runs where Sift runs. Sift's Docker image carries `mc` at `/usr/bin/mc`, so with compose there is nothing to install. Upgrading from an image without it, rebuild: `make image && docker compose up -d`. A plain `docker compose up` reuses the old `sift:latest`.

When you run Sift directly, install `mc` on that machine. MinIO archived `mc` in 2025. It no longer offers downloads or a Docker image, and it gets no security updates. Its last release, RELEASE.2025-08-13T08-35-41Z, still builds from source with Go, and it is the one the image carries. The command below names it by its Go version:

```sh
CGO_ENABLED=0 go install github.com/minio/mc@v0.0.0-20250813083541-7394ce0dd2a8
```

This puts `mc` in Go's `bin` folder (`go env GOPATH`/bin). Put that folder on the `PATH` that Sift starts with.

**When an import fails**, the panel says why in a sentence: `mc` is not installed where Sift runs, the command failed (its exit status and its last line, such as an access error), it ran longer than `SIFT_MINIO_TIMEOUT`, or it left no files for those days. *What the command wrote* shows its output.

## Who can see what

There are two kinds of visitor. The **admin** signs in with `SIFT_ADMIN_PASSWORD` and can do everything: upload, delete, rescan, dismiss events, mute signatures, edit rules, read the settings. A **viewer** can read everything a report has to say — the list, the timeline, every submission page and tab, the search, the download, the analysis and signature pages — and change nothing but its own name and whether a report is reviewed; the page shows no upload box, no Delete, no Rescan, no Rules or Settings, and a *Sign in* link for the admin. `SIFT_VIEWER_ACCESS` decides who counts as a viewer: nobody (`admin`, the default: every page needs the admin login), anyone who reaches the service (`open`, for a trusted network), or whoever knows `SIFT_VIEWER_PASSWORD` (`password`; the admin password works on the same sign-in page and opens everything). Whatever the mode, a write without the admin's session is refused. For a team, `password` is the recommended mode: the logs still carry internal host names and key ids, which `open` shows to anyone on the network.

**Names and reviews.** Sift has no accounts, so the sign-in form asks for a name — required with the viewer password, optional for the admin (who is asked for it the first time they review); the browser offers it again next time, and the top bar changes it. With `SIFT_VIEWER_ACCESS=open` a reader needs no password at all: *Add your name* in the top bar is enough to be listed and to review. Opening a report records that name, so the report says who has seen it. Anyone signed in — the admin or a viewer — can mark a report *in review* or *reviewed*, with a note, from the pill in its header; the list shows who reviewed what and can show only the reports nobody has reviewed yet.

Sign-in attempts are limited per client address: five wrong passwords lock that address out for 15 minutes. Sift sees the address the connection comes from and deliberately ignores `X-Forwarded-For`, so behind NAT, a reverse proxy or Docker Desktop's port forwarding every visitor arrives from one address and shares one allowance — five wrong passwords from anyone lock everyone, the admin included, out for 15 minutes. Wait it out, or restart the service to clear it.

## Operating it

Everything Sift keeps is in `SIFT_DATA_DIR`: `app.db` with its `-wal` and `-shm` files, and `files/`. Nothing else is configured anywhere. Sift must be able to write all of it; if it cannot, it refuses to start with a sentence naming the path and the fix.

### With compose

The data lives in the named volume `sift-data` (compose calls it `<project>_sift-data`, where the project is the directory name — `docker volume ls` shows it). The container runs as uid 65532, so every file in the volume must belong to that user.

- **Back up**: stop, copy the volume out, start again.
  ```sh
  docker compose stop
  docker compose cp sift:/data ./sift-backup
  docker compose start
  ```
- **Restore**: let compose create the container and the volume if this machine has never run the stack (`create` is harmless when it has), stop, copy the backup into the volume *and give it to uid 65532* in one one-shot container (the Sift image has no shell, so a small one does it), then start. Skipping the `create` on a fresh machine makes the `docker run` create the volume itself, which compose then refuses to own ("volume … was not created by Docker Compose") and `docker compose start` finds no container to start. Skipping the `chown` leaves the files to root: Sift then cannot write its database and says so at start, and `restart: unless-stopped` retries forever.
  ```sh
  docker compose create
  docker compose stop
  docker run --rm -v <project>_sift-data:/data -v "$PWD/sift-backup:/backup:ro" alpine \
    sh -c 'cp -a /backup/. /data/ && chown -R 65532:65532 /data'
  docker compose start
  ```
  In Git Bash on Windows, MSYS rewrites the `/backup` mount path ("cp: can't stat '/backup/.'"); run the `docker run` line with `MSYS_NO_PATHCONV=1` in front of it. Keep `./sift-backup` where it is: it is ignored by git and by the image build.
- **Delete**: one submission from its page (*Delete* removes its rows and its files); everything with `docker compose down -v`, which removes the container and the volume compose created. A volume made by hand (a restore that ran its `docker run` before compose ever did) survives `down -v`: `docker volume rm <project>_sift-data` removes it.
- **Reclaim space**: deleting reports frees pages inside `app.db` that SQLite keeps for reuse, so the file does not shrink by itself. When Sift starts and finds a quarter of the database (at least 4 MB) free, it reclaims the space itself once the listener is up: the log says so first, with the size, then reports the result; pages and `/healthz` answer meanwhile, and uploads wait until it is done. Above 512 MB it leaves the moment to you — the log says so — because a rewrite that size holds uploads for a minute or more. Then, at a quiet moment:

  ```sh
  docker compose stop && docker compose run --rm sift -reclaim && docker compose start
  ```

  It needs free disk up to the database's size while it runs.
- **Upgrade**: `git pull`, then `make image && docker compose up -d` (`docker compose up -d --build` works too, but its image cannot name the commit on the Settings page). Schema migrations apply at start and are append-only, so an older `app.db` is carried forward; any built-in rule a release adds is seeded at start (by name, so one you switched off stays off). If a release changed how signatures are computed, press *Rescan all* on the Settings page once (it clears dismissals, as above). A rescan re-reads events, not the header: if a release changed how the header card is parsed (device, OS, app version, feedback), those values stay as the older release read them until the report is uploaded again — delete it and upload it anew. *Rebuild missing indexes* repairs a submission whose sidecar index went missing.
- **Keep the named volume.** Bind-mounting a host folder at `/data` works, but on Docker Desktop (Windows, macOS) it makes SQLite 20–40 times slower: the analysis page took 3.8–7.3 s on a bind mount against 123–181 ms on the named volume.
- **Behind a TLS-inspecting proxy**: the first `docker compose up` builds the image and needs Docker Hub, `gcr.io` and `proxy.golang.org`. A proxy that re-signs TLS makes the builder's `go mod download` fail with `x509: certificate signed by unknown authority`. Build the binaries on the host instead, whose Go trusts the machine's certificates, and put them in the release Dockerfile's final stage:
  ```sh
  mkdir -p dist/data
  CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath \
    -ldflags="-s -w -X main.version=$(git describe --tags --always --dirty) -X github.com/Muath-Hamad/sift/internal/web.buildCommit=$(git rev-parse HEAD) -X github.com/Muath-Hamad/sift/internal/web.buildCommitTime=$(git log -1 --format=%cI)" \
    -o dist/sift ./cmd/sift
  CGO_ENABLED=0 GOOS=linux GOARCH=amd64 GOBIN= go install -trimpath -ldflags="-s -w" \
    github.com/minio/mc@v0.0.0-20250813083541-7394ce0dd2a8
  cp "$(go env GOPATH)/bin/linux_amd64/mc" dist/mc 2>/dev/null || cp "$(go env GOPATH)/bin/mc" dist/mc
  docker build -t sift:latest -f- dist <<'EOF'
  FROM gcr.io/distroless/static:nonroot
  COPY sift /sift
  COPY mc /usr/bin/mc
  COPY --chown=65532:65532 data /data
  VOLUME ["/data"]
  EXPOSE 8080
  USER nonroot
  ENTRYPOINT ["/sift"]
  EOF
  docker compose up -d --no-build
  ```
  The `-X` flags are what `make build` passes, so Settings › About names the tag and the commit; without them the image says `dev`. The `mc` lines build the MinIO client that the release image carries for Import from MinIO. Go puts a cross-built binary under `bin/linux_amd64`, and a Linux host's own build directly in `bin`. `dist/` is ignored by git and by the image build.

### Run directly

- **Back up**: stop the service and copy `SIFT_DATA_DIR` whole.
- **Restore**: put the copy back under the same path, owned by the user that runs Sift, and start.
- **Delete**: a submission from its page, or everything by removing the data directory.
- **Reclaim space**: as under compose; with the service stopped, `sift -reclaim` in the same environment (`SIFT_DATA_DIR`) rewrites the database compactly.
- **Upgrade**: rebuild and restart; the same notes as under compose apply.

### Password hashes in `.env`

A `bcrypt:` hash is full of `$`, which compose and `make run` (`. ./.env`) both treat as the start of a variable. Put the value in single quotes and both pass it through untouched:

```sh
SIFT_ADMIN_PASSWORD='bcrypt:$2a$10$…'
```

Unquoted, the hash arrives mangled and Sift refuses to start.

### Watch

The Settings page shows the configuration the service is running with, the storage it uses and the version. Its *Build* row names the commit, the commit's time and the Go toolchain when the binary was built with `make build` or the image with `make image`, which stamp them; an image built by `docker compose up --build` has no `.git` to read and shows the toolchain alone.

## Working on it

`docs/02-agent-instructions.md` is the build contract; `docs/04-tasks.md` is the ordered plan; the queue is in Linear, and every piece of work is an issue there before it starts. `make build test lint` must pass before anything is done — `make test` also fails when a package's test coverage drops under its floor, and `make lint` runs `go vet` and staticcheck, which it needs installed (`go install honnef.co/go/tools/cmd/staticcheck@latest`) — and `make e2e` drives the real UI in a headless browser. Pull `main` before you branch; ship tests with every change.
