# Sift

Sift is a self-hosted workbench for the debug logs a privacy-first messaging app's users send in. Drop in one report or a hundred; each is parsed, its crashes and errors are flagged, and across reports Sift shows which problems recur, how many devices they hit, and which app version introduced them — all on your own machine, with no network access required and no byte leaving your building. One Go binary, one SQLite file, one container.

## Run

```sh
cp .env.example .env        # set SIFT_ADMIN_PASSWORD
docker compose up           # then open http://localhost:8080
```

From source: `make build && SIFT_ADMIN_PASSWORD=… ./bin/sift`. The service refuses to start without a password and says so.

## Environment

| Variable | Default | Meaning |
|---|---|---|
| `SIFT_PORT` | `8080` | Listen port |
| `SIFT_BIND` | `0.0.0.0` | Listen address |
| `SIFT_DATA_DIR` | `/data` | Database + files |
| `SIFT_ADMIN_PASSWORD` | *(required)* | Plain password or `bcrypt:` prefixed hash |
| `SIFT_SESSION_TTL` | `720h` | Cookie lifetime |
| `SIFT_COOKIE_SECURE` | `false` | Set `Secure` on the session cookie |
| `SIFT_MAX_UPLOAD_MB` | `64` | Per-file upload cap |
| `SIFT_PARSE_WORKERS` | `2` | Concurrent parse jobs |
| `SIFT_LOG_LEVEL` | `info` | slog level |
| `SIFT_APP_PACKAGE_PREFIX` | `org.thoughtcrime.securesms` | Android: first stack frame under this prefix is the app frame |
| `SIFT_IOS_APP_PREFIX` | *(unset)* | iOS: same role, the app's binary image name in stack frames; unset until the owner names it (anatomy §11.11), when the first frame stands in |

## Working on it

`docs/02-agent-instructions.md` is the build contract; `docs/04-tasks.md` is the ordered plan; the queue is in Linear. `make build test lint` must pass before anything is done.
