# Decisions

Choices the architecture doc leaves open, or corrections to it. Three lines each: date, decision, reason, alternatives rejected. Newest at the bottom.

- **2026-09-02 · Module path `github.com/Muath-Hamad/sift`.** Matches the remote. Rejected: a vanity path — nothing imports this module.
- **2026-09-02 · Sidecar entry record is 32 bytes, not 24.** §7's fields sum to 26; padded to 32 so `ts_ms` is 8-byte aligned and there is room for a future flag. Rejected: 26 unpadded (unaligned i64), 28 (odd alignment).
- **2026-09-02 · `submissions.os_version` / `os_build` instead of `android_version` / `android_build`.** Shared table, two platforms in v1. Rejected: keeping the Android names and documenting that iOS fills them.
- **2026-09-02 · `ingest` asks `parse.Detect` which member of a zip is the log.** Keeps `ingest` free of any grammar; means task 2.0 precedes 2.2. Rejected: a banner-regex check inside `ingest` (Android-only), duplicating detection per platform.
- **2026-09-02 · Normalizer runs the integer step before the hex step.** RE2 has no lookahead; ordering is what stops a 13-digit epoch from becoming `<hex>`. Rejected: a Go-side "contains a letter" check after a hex match (works, but two mechanisms for one rule).
- **2026-09-02 · Go 1.27 from a per-user SDK (`~/sdk/go`), no system install.** No admin needed; the Dockerfile pins its own toolchain anyway. Rejected: winget/choco installs (elevation), Docker-only builds (slow iteration).
- **2026-09-02 · `Makefile` builds `bin/sift.exe` on Windows, `bin/sift` elsewhere.** Windows will not exec a PE without the extension. Rejected: always `.exe` (wrong in the container), a `.bat` wrapper.
- **2026-09-02 · The image pre-creates `/data` owned by uid 65532.** A named volume mounted there inherits that ownership on first use, so the nonroot service can write. Rejected: running as root; an entrypoint `chown` (distroless has no shell).
- **2026-09-02 · ULIDs are hand-rolled in `files/ulid.go`.** ~60 lines, no dependency, time-sortable, validated on every path that touches `files/`. Rejected: `github.com/oklog/ulid` (a module for one function).
- **2026-09-02 · Platform detection is a method on an explicit `parse.Registry`, not a package-level `Detect`.** `main` registers platforms and hands the registry to `ingest`; tests build their own. Rejected: `init()`-time registration (import side effects; untestable in isolation).
- **2026-09-02 · The 8× decompression-ratio guard applies only above 32 MB decompressed.** §11 states it unconditionally, but ordinary log text compresses 10–20×, so the ratio alone would reject real reports; the 256 MB absolute cap is the guard that matters. Rejected: dropping the ratio rule (it still catches a tiny upload expanding to hundreds of MB), applying it unconditionally (false positives on every gzip upload).
