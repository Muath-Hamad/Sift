# Design deliverables

The output of the Claude Design pass over `docs/05-design-spec.md`, vendored verbatim. These are the handoff source: `internal/web/static/app.css` is **generated** from `tokens.css` + `components.css` + `internal/web/static/app-extra.css` by `make css` (which `make build` and `make test` run first). Edit the sources, never `app.css`.

| File | Status |
|---|---|
| `tokens.css` | In use. One value differs from the spec: `--fg-2` is `#8f969f` (spec: `#7a828c`) to reach 4.5:1 on `--bg-2`; the spec sanctions this in §4.1 and §11 and now records the new value. |
| `components.css` | In use. `.thr` is `6ch` (spec §8 said `5ch`) so `[main]` stays pre-aligned. `.artboard` and `.mock-*` rules are mockup scaffolding; the real shell is `.shell` in `app-extra.css`. |
| `icons.html` | In use as `internal/web/templates/icons.html`, inlined once per page. |
| `submission.html` | Implemented: `internal/web/templates/submission.html` + `static/js/viewer.js` + `static/js/submission.js`. The mockup's rows are the literal DOM `viewer.js` builds. |
| `submissions.html`, `analysis.html`, `signature.html`, `rules.html`, `settings.html`, `login.html` | Still in the design project; vendored when their task starts. |

The mockups use inline `style=""` attributes; the real pages cannot (the CSP is `default-src 'self'` with no `unsafe-inline`), so every inline style became a class in `app-extra.css`.

Project: https://claude.ai/design/p/51e37122-98a6-45a9-88f6-c8bf594a679c
