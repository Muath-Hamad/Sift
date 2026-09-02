# Dependencies

Every module outside the standard library, with one line saying why it earns its place against the ≤ 30 MB RSS / ≤ 20 MB image budget. Add a line before adding the dependency.

| Module | Added in | Why |
|---|---|---|
| `modernc.org/sqlite` v1.57.0 | 0.3 | Pure-Go SQLite with FTS5; the only sanctioned datastore, no CGO so the binary stays static. Binary cost measured in 0.4, where main first links it. |

Planned, not yet added: `golang.org/x/crypto/bcrypt` (1.1 — the `bcrypt:` password form).

Vendored, not a module: `htmx.min.js` 2.x in `internal/web/static/` (0.4).
