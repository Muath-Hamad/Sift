# Dependencies

Every module outside the standard library, with one line saying why it earns its place against the ≤ 30 MB RSS / ≤ 20 MB image budget. Add a line before adding the dependency.

| Module | Added in | Why |
|---|---|---|
| `golang.org/x/crypto` v0.55.0 | 1.1 | `bcrypt` for the `bcrypt:` password form. Only that package is linked. |
| `modernc.org/sqlite` v1.57.0 | 0.3 | Pure-Go SQLite with FTS5; the only sanctioned datastore, no CGO so the binary stays static. Measured in 0.4: binary 1.7 MB → 13.2 MB with sqlite linked. |
| `github.com/chromedp/chromedp` v0.16.0 · `github.com/chromedp/cdproto` | e2e harness | Drives the already-installed Chrome/Edge over the DevTools protocol so an agent can verify the real UI. Test-only under the `e2e` build tag; not in the binary, and no npm or downloaded browser. `cdproto` is imported directly for `runtime.EvaluateParams` (awaiting a promise). Pulls `chromedp/sysutil`, `gobwas/{ws,httphead,pool}` and `go-json-experiment/json` — all `e2e`-only too. |



Vendored, not a module: `htmx.min.js` **2.0.10** (51 KB) in `internal/web/static/`, added in 0.4 from the npm dist build. Update by replacing the file and this line.

The iOS track (tasks 2i.0a–2i.8, 5.3i, 5.2i) and the shared changes made for it (2.10, 4.5) added no module: the iOS parser, the joined-zip extractor and the normalizer tokens are standard library only. Checked 2026-09-08.
