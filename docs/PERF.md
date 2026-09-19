# Performance verification (task 7.1)

Measured 2026-09-08 on the owner's development Mac (Apple silicon, macOS 26.6, Go 1.x, `make build` binary) against the budgets of `03-system-architecture.md` §17. Every number below is what a fresh run of the named test or script printed; the tests run on every `make test` (the large-file ones skip under `-short`), so the budgets are checked on every change, not just once.

## Results

| Operation | Budget (§17) | Measured | How |
|---|---|---|---|
| Parse + index + analyze a 15 MB Android log | ≤ 3 s, ≤ 40 MB peak RSS per worker | 0.25 s parse; 11.7 MB heap in use after, 97 MB allocated during; **0.96 s end to end** (upload → ready) with the server's RSS peaking at **51.0 MB**, 29 MB above idle | `TestLargeLogMemory` (129 857 lines / 114 716 entries); `load.sh` sampling `ps -o rss` every 100 ms during an upload to a running server |
| Parse + index + analyze a 15 MB iOS log | same | 0.34 s parse; 10.4 MB heap in use after, 87 MB allocated during; **1.31 s end to end**, RSS peaking at **55.6 MB**, 34 MB above idle | `TestLargeIOSLogMemory` (103 883 lines / 99 923 entries); `load.sh` |
| Viewer window (200 entries, filtered) | ≤ 30 ms server | **2.5 ms** best of 5 on the 114 716-entry file | `TestLinesAPILargeFileLatency` |
| In-file search, 15 MB | ≤ 150 ms | **15 ms** plain (3 700 matches), 14 ms case-insensitive, **97 ms** regex (5 000 matches), 12 ms no match | `TestSearchLargeFileLatency` |
| Timeline (1 000 submissions) | ≤ 50 ms | **1 ms** median in every shape: upload and content mode, all time, 90 days, 7 days by hour | `TestAnalysisPageBudget` on the `testdata/gen` dataset (1 000 submissions, 189 162 signatures, 198 537 occurrences) |
| Analysis page | ≤ 300 ms | **138 ms** default (last 30 days), 189 ms all time, 191 ms by occurrences, 213 ms with muted shown, 98 ms filtered by version, 128 ms by device; signature page 4 ms | `TestAnalysisPageBudget` |
| Idle RSS after 10 minutes | ≤ 30 MB | **21.8 MB** after 11 minutes serving nothing (fresh data dir, two workers) | `ps -o rss` on the running binary |
| Image size | ≤ 20 MB | binary **13.6 MB** (static, `-s -w`) on the Mac. Measured 2026-09-19 (below): Linux binary **14,680,224 B**, image **17,051,862 B** (17.05 MB) — inside the budget | `make size` |
| Upload of 100 × 3 MB zips | no per-file failure due to memory | not a timed budget; each upload streams to a temp file under the size cap and parses on the worker pool, and the 15 MB runs above show the per-file cost | — |

## Re-measured 2026-09-19 (v1 acceptance: the container, and Windows)

The acceptance screening ran the release image under Docker Desktop and the binary on Windows 11, and measured again:

| Operation | Budget (§17) | Measured 2026-09-19 |
|---|---|---|
| Image size | ≤ 20 MB | **17,051,862 B** (17.05 MB, decimal); the Linux binary inside it **14,680,224 B** |
| Idle RSS | ≤ 30 MB | **18.1 MB** |
| Ingest a 15 MB log, upload → ready | ≤ 3 s | **1.5–1.8 s** |
| Analysis page, 1,000 submissions | ≤ 300 ms | **191 ms** p95 |
| In-file regex search, pathological pattern | ≤ 150 ms | **366 ms** worst case — a documented miss: Go's regexp is linear-time, so it never hangs, and ordinary queries stay ≤ 12 ms (`docs/DECISIONS.md`, 2026-09-19) |

`make size` prints bytes and decimal megabytes (1 MB = 1,000,000 bytes), the unit of the image budget; before 2026-09-19 it printed MiB labelled "MB".

## Reading the memory numbers

§17 says "≤ 40 MB peak RSS per worker". The process as a whole sits at 21.8 MB idle and peaks at 51–56 MB while one worker parses a 15 MB file, so the worker's own cost is 29–34 MB — inside the budget, with the Go runtime, the HTTP server and SQLite's page cache making up the rest. The parser itself holds about 11 MB of live heap: it streams the file and never keeps it whole (the 87–97 MB allocated during a parse is garbage the collector reclaims as it goes). RSS does not fall back to idle after a parse (55.6 MB after the two uploads), which is the Go runtime keeping freed spans for the next parse rather than returning them to the OS at once; `GOMEMLIMIT` would cap it if a deployment needed to.

## How to reproduce

```sh
make test                                   # every budget test except the image
go test ./internal/web -run TestAnalysisPageBudget -v    # the 1 000-submission dataset
make image && make size                      # the image, where the registries are reachable
```

The idle and peak-RSS figures come from running `bin/sift` against an empty data directory, waiting ten minutes, reading `ps -o rss= -p <pid>`, then uploading a 15 MB log with `curl` while sampling the same every 100 ms. The 15 MB files are the fixtures' bodies repeated, exactly as the two memory tests build them.
