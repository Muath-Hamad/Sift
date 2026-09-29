# e2e — browser-level checks and a page inspector

These are the only tests that see what a person sees: real HTML, real CSS,
real JavaScript, a real browser. Everything below `e2e/` sits behind the
`e2e` build tag, so `go build ./...`, `go test ./...` and `bin/sift` never
compile it and chromedp never reaches the shipped binary.

## Running

```
make e2e                        # the whole suite
go test -tags e2e -count=1 ./e2e -run TestSearch -v
```

Each test starts its own Sift — `store.Open` on a temp `DATA_DIR`,
`Migrate`, the `files` directory, a `parse` registry with the Android
parser, `ingest.New(...).Start`, `web.New(...)` — behind `httptest`, and
its own headless browser tab. Nothing is shared between tests, and nothing
touches a running server or its data directory. The suite takes about five
seconds.

| Variable | Meaning |
|---|---|
| `SIFT_E2E_BROWSER` | Full path to the browser to drive. Without it, Edge and Chrome are looked for in the usual places for this OS, then on `PATH`. When nothing is found every test skips with one sentence saying so. |
| `SIFT_E2E_SHOTS=1` | Also write the milestone screenshots the tests mark with `stage(...)`, not only the failure ones. |

Screenshots land in `e2e/out/` (git-ignored) as `<test>-<name>.png`. A
failing test always leaves one, so the first thing to do with a red run is
look at the picture.

## Looking at a page: `e2e/shot`

`shot` signs into a *running* server and photographs one page. This is how
an agent looks at the UI.

```
make shot PAGE=/submissions/01M1HS2W94W07HB18D8QN88J5B OUT=out.png
make shot PAGE=/ SHOT_FLAGS='-text'
make shot PAGE=/submissions/01M1… SHOT_FLAGS='-full -wait "#viewer .row"'

go run -tags e2e ./e2e/shot -base http://localhost:8080 -password demo \
    -path /submissions/01M1… -out shot.png -html dom.html -text
```

Defaults: `BASE=http://localhost:8080`, `PASSWORD=demo`, `PAGE=/`,
`OUT=shot.png`. `SHOT_FLAGS` passes the rest through.

| Flag | |
|---|---|
| `-base` | server to sign into |
| `-password` | admin password; empty skips signing in |
| `-path` | page to open |
| `-out` | PNG to write; empty writes none |
| `-html FILE` | write the page's outer HTML |
| `-text` | print `document.body.innerText` to stdout |
| `-wait SEL` | wait for a CSS selector before capturing |
| `-width` / `-height` | viewport, default 1280×800 |
| `-full` | capture the whole scrollable page |
| `-headed` | show the browser window |
| `-settle` | extra draw time, default 400 ms |

**Git Bash:** the shell rewrites a leading `/` into a Windows path before
`make` or `go` ever see it. Write `PAGE=submissions/01M1…` without the
leading slash, or prefix the command with `MSYS_NO_PATHCONV=1`. The tool
says so if it happens.

## Adding a test

1. Read the DOM first — `internal/web/templates/*.html`,
   `internal/web/static/js/viewer.js`, `submission.js`. Select on ids and
   `data-*` attributes; never on structure that a redesign will move.
2. Start with `s := newSession(t)`. Then `s.login(t)`, or
   `id := s.readyMock(t)` for a parsed copy of the Android oracle
   (`testdata/android/mock-submission.zip`), or `s.openViewer(t, id)` for
   the log viewer with no filters carried over in the URL.
3. Never sleep. The helpers on `*session` cover the waiting:

   | Helper | For |
   |---|---|
   | `waitFor(t, what, expr)` | poll a JavaScript expression until it is true |
   | `waitText(t, what, expr, want)` | poll until an expression equals a string |
   | `waitSelector(t, what, sel)` | poll until a selector matches — use this, not `chromedp.WaitVisible`, after a click that navigates |
   | `waitRows(t, what, n, pred)` | poll until the viewer shows exactly *n* rows, all matching a predicate over `r` |
   | `click(t, what, sel)` | click, retrying while the row list is rebuilt underneath |
   | `clickUntil(t, what, sel, cond)` | click again if the first one was swallowed by a re-render |
   | `str` / `num` / `jsonEval` | read a value out of the page |
   | `bodyText` / `mustContain` | assert on what the page says |
   | `shot` / `stage` | photograph the page always / only under `SIFT_E2E_SHOTS=1` |

4. Assert against the oracle's real numbers. The Android mock is 1,068
   lines and 540 entries: LOGGER has 340 entries (24 of them W) starting at
   line 669, LOGCAT has 200 including two buffer markers, the failing job
   `JOB::c0d2429f-…` appears on lines 827, 884, 924 and 935, and the
   built-in rules find twelve events (the "Job failed" one on line 935). The
   real export records no jobs, so the related-lines drawer is walked on
   `testdata/android/synthetic/prefix-rows.txt`, where `JOB::b8e2c4d6-…`
   has a JOBS row and lines 520–523. If those change, a parser changed and
   the test changes deliberately with it.

## Why clicks retry

The log viewer is virtualized: it rebuilds its rows on every scroll and
resize. A click whose press and release straddle a rebuild is retargeted
by the browser to a common ancestor, and the delegated handler never sees
the element — the click is simply lost. `click` and `clickUntil` handle
that; every use is idempotent, so a repeat is harmless. Do not "fix" a
flaky click with a sleep.
