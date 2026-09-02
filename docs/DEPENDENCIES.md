# Dependencies

Every module outside the standard library, with one line saying why it earns its place against the ≤ 30 MB RSS / ≤ 20 MB image budget. Add a line before adding the dependency.

| Module | Added in | Why |
|---|---|---|
| `modernc.org/sqlite` modernc.org/sqlite | 0.3 | Pure-Go SQLite with FTS5; the only sanctioned datastore, no CGO so the binary stays static. Costs ~9 MB of binary; measured in 0.3. |

Planned, not yet added: `golang.org/x/crypto/bcrypt` (1.1 — the `bcrypt:` password form).

Vendored, not a module: `htmx.min.js` 2.x in `internal/web/static/` (0.4).
