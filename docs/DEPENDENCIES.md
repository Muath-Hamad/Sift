# Dependencies

Every module outside the standard library, with one line saying why it earns its place against the ≤ 30 MB RSS / ≤ 20 MB image budget. Add a line before adding the dependency.

| Module | Added in | Why |
|---|---|---|
| *(none yet — stdlib only)* | 0.1 | |

Planned, not yet added: `modernc.org/sqlite` (0.3 — pure-Go SQLite, no CGO, the only sanctioned datastore); `golang.org/x/crypto/bcrypt` (1.1 — the `bcrypt:` password form).

Vendored, not a module: `htmx.min.js` 2.x in `internal/web/static/` (0.4).
