# Sift — Design Specification

For Claude Design. Produce static HTML + CSS mockups that Claude Code will turn into Go templates and a single stylesheet without changing structure. Everything here is a constraint unless marked *open*.

Companion documents: `03-system-architecture.md` (what each screen shows and which endpoint feeds it), `04-tasks.md` (build order).

---

## 0. The 11.1 redesign — what replaced what

The owner asked for a new UI (SIF-123, 2026-09-30): easy to control, easy to filter, usable by anyone in any situation. §1–§12 below are the original v1 design; where they disagree with this section, this section wins. The class names they define were kept, so the templates and the tests still speak them.

**Replaced rules.**

| v1 rule | Now |
|---|---|
| Dark only, no toggle (§1) | Light, Dark and High contrast, or the system's choice (`prefers-color-scheme`, `prefers-contrast: more`). The theme menu sits in the app bar; the choice is kept in the browser (`localStorage["sift-theme"]`) and `/static/js/theme.js`, a blocking script before the stylesheet, sets `data-theme` on `<html>` before the first paint. |
| No brand accent (§3) | One accent, indigo (`--accent`), for what can be clicked or is selected: links, the primary button, the current page, a set filter. Level and severity colours still mean only level and severity. |
| No shadows, no rounded cards, no all-caps labels (§3) | Cards (`--r-2`/`--r-3`) with soft shadows (`--shadow-1..3`); table headers and panel section titles in small capitals. A label a test or a screen reader reads as text stays in sentence case. |
| Mobile is not a target (§1) | Phones work: see *Phones* below. |
| No logo, text nav (§5) | A logo mark beside the wordmark; nav items carry an icon; the bar holds "Search or jump to…" (the palette) and the theme menu. |

**Tokens.** `design/tokens.css` defines the light theme on `:root` and overrides it under `:root[data-theme="dark"]` and `:root[data-theme="contrast"]`. New beside §4's names: `--input-bg`, `--accent`, `--accent-hover`, `--accent-fg` (accent as text), `--accent-soft`, `--on-accent`, the `--sev-*-soft` fills badges sit on, `--bar-*` (timeline bars), `--danger-soft`, `--ok-soft`, `--row-w`/`--row-e` (warning and error row tints), `--scrim`, `--shadow-1..3`, `--t-2xl`, `--r-3`, `--r-pill`, `--ctl-h`, `--ctl-h-sm`, `--z-palette`, `--z-toast`. `--fg-3` is decoration only in every theme; readable quiet text is `--fg-2`. `internal/web/contrast_test.go` checks every text pair at 4.5:1 (focus ring 3:1) in each of the three themes.

**New pieces.**
- *Command palette* (`.palette`): Ctrl+K, ⌘K or the bar's button, on every page. Lists the pages, the common actions (upload, keyboard help, copy link, log out) and the themes; from two typed characters also the reports and signatures that match (`GET /api/search`, reports dated in the viewer's zone, severity as a badge). ↑↓ move, Enter opens, Ctrl/⌘+Enter opens in a new tab, Esc closes and gives focus back.
- *Facets panel* (`.facets`, left of the log): Level, Tags (with a finder past eight tags, the busiest twelve then "Show all"), Thread and Version, each value with its count — the entries choosing it would show under every *other* filter (`GET /api/submissions/{id}/facets`) — and a thin proportion line under it. A click filters exactly as the toolbar does; the head has Clear and a close button. Open by default from 1100 px; its open or closed state is remembered. Each row also has `.facet-act` buttons, *Only* and *Hide* (12.2), siblings of the row's button. They sit over the end of the label, left of the count's 7ch column, on hover and focus-within, and in the row's flow, always shown, on touch screens and phones.
- *Filter chips* (`.active-filters`, `.chip-filter`): "Filtered by" above the list and the analysis page, one chip per filter that links to the page without it, then Clear all. A set filter's pill is `.select.is-set`. A date window is named in the viewer's zone (`data-local-window`, `time.js`).
- *Report header*: `.tiles` are chips — Crashes, Errors, Exceptions tinted by severity when not zero, and Worst — then the facts as one wrapping line of label and value (`.hp-facts`), then the message (`.quote`). The rescan warning sits under the buttons it warns about. *Copy link* copies the page's address with the filters it shows.
- *Toasts* (`.toasts`, bottom centre) confirm a copy; notices still appear where the action happened.
- *Empty states* (`.empty-hero`): an icon, the sentence §10 gives, one line of help and at most one button.
- *Hide lines like this* (11.4): a quiet eye-off button at the end of every log row (on hover and on the cursor row; always on touch screens) and the key `h` open a `.row-menu` naming the row and offering to hide its shape, hide its tag, or show its shape alone, each with its count. What is hidden is a `.chip-hide` in the filter bar (`.chip-only` for "Only") and a Hidden section at the top of the Filters panel, each with ×; the action's notice carries an Undo. Below a rule, *See it across all reports* (11.12) links to the shape's signature page, with "in N reports · M lines" or "only this report has it so far".
- *Names and reviews* (11.5): the sign-in form's optional *Your name*; a `.nav-name` button in the bar opening a `.name-pop` form; in a report's header a `.review-pill` (Not reviewed / In review · name / Reviewed · name, with how many have seen it) opening a `.review-pop` with the note, the admin's actions and *Seen by*; a `.review-tag` in the list's Review column (`--ok` on `--ok-soft` for reviewed, the accent for in review) and a Review filter pill.
- *New to you* (11.13): for a reader with a name, a `.new-dot` before a row's device marks a report they never opened (the name in bold) or one whose review someone else changed since they opened it (a ring, titled with who and what). A *New to you* check in the filter bar counts them in an accent `.new-count` and lists only them (`?unseen=1`), with its own empty state, *Nothing new to you*. The reader is the session's name, never the address's.
- *Import from MinIO* (11.14): beside *Upload reports* for the admin, when `SIFT_MINIO_COMMAND` is set. It opens a panel shaped like the upload's (`.upload.import`) that shows the command (credentials masked), three quick ranges, two dates and the last run. The run polls every 2 s while it runs, then lists its files as the upload's rows, with a one-line summary, or a failure sentence with *What the command wrote*.
- *Introductions* (11.2): a `.subtitle` sentence under every page title (`.page-lead` under a signature's), a folding `details.intro` "How it works" with an `.intro-list` on the pages with more to say, and a `.tab-intro` line at the top of a report tab; closed by default, so a returning reader loses no room. Admin-only actions are explained to the admin alone.

**Phones** (≤ 640 px, and the report page up to 768 px or under 560 px tall): the main links become a tab bar of icon over label; a submission row becomes a card (device and severity, then when, OS and app, then the counts that are not zero, then the message); the report page scrolls as a whole and the log keeps a screenful of its own; the facets and events panels open over the log. `html { scroll-padding-top }` keeps what scrolls into view clear of the sticky bar.

**Contracts that did not move.** 20 px log rows and the level colours' meaning (§8); the timeline's column fit — 3 px columns, 2 px gaps, 4 px padding, which `timeline.go` assumes when it picks hour, day, week or month (§9); no inline `style` attributes and no inline scripts (the CSP); every error a sentence (§10).

**Seeing it.** `make gallery GALLERY=dir THEMES=light,dark,contrast` writes every view, desktop and phone, in each theme (`e2e/gallery_test.go`).

---

## 1. How to use this document

**Deliver**
- One HTML file per screen in §7, plus one `tokens.css` and one `components.css` shared by all. Screens must render standalone by opening the file — no server.
- Use the exact CSS variable names in §4 and the exact class names in §8–§10. Claude Code will keep them.
- Use the real content in §7 wireframes (device names, tags, messages from the mock log). No lorem ipsum, no invented app names.
- Fill states: each screen file should include its empty state and one error state as additional sections at the bottom, clearly separated, so both are designed.

**Platforms**
- Both Android and iOS reports appear in every list. Platform is conveyed by the OS column text (`Android 11`, `iOS 15.1`) and the header line on the submission page — no icon, no colour, no extra column. The only platform-aware control is the `Platform` filter.

**Constraints**
- Offline: no webfonts, no icon fonts, no CDN, no external images. Icons are inline SVG, 16 px grid, stroke 1.5, currentColor. Keep the icon set under 20 glyphs.
- No framework, no preprocessor. Plain CSS with variables. No JS in the mockups beyond what is needed to show a state (a class toggle is fine).
- Dark only. There is no light theme and no toggle.
- Desktop first (1280–1920 wide). Must not break at 1024. Mobile is not a target, but nothing should overflow horizontally at 768.
- Dense. This is a tool used for hours by one expert. Prefer information density over whitespace; prefer showing over hiding.

---

## 2. Context

Sift is a workbench for reading debug logs from a privacy-first messaging app. One admin drops in zipped reports; the app parses them, detects crashes and errors, and lets the admin browse a timeline, read logs in a colored viewer, and see which problems recur across reports.

The user is a developer. They already read logs in Android Studio's logcat every day. The viewer must feel like that tool — same color logic, same monospace density — so that zero learning is needed. The rest of the app should feel like it belongs to the same person: quiet, precise, fast.

Primary jobs, in order of time spent:
1. Read a log and find the problem (viewer).
2. Scan what came in and how bad it was (timeline + list).
3. Ask "is this new, and how many does it hit?" (analysis).
4. Tune what counts as a problem (rules, mute, dismiss).

---

## 3. Direction and principles

**The log is the hero.** The viewer takes the full width and height it can get. Chrome around it is thin. Nothing competes with the color of the log lines.

**Color means severity, and nothing else.** The palette's accents are the five log levels and the four severities. There is no separate "brand" accent color. Interactive elements are identified by shape and contrast, not by a brand hue. This keeps the eye trained: if something is amber, it is a warning.

**One memorable element: the timeline.** It is the first thing seen after login and the only place with visual boldness — tall stacked bars in severity colors on a quiet field. Everything else is restrained.

**Structure is information.** Borders, indents, and monospace are used where they encode something (a table, a stack frame, a log line), never as decoration.

**Nothing moves unless the user moved it.** No entrance animations. Expanding a stack, opening a drawer, and confirming an action may animate ≤ 150 ms.

**Words are plain.** Sentence case. Verbs on buttons say what happens. Errors say what went wrong and what to do.

Explicitly avoid: gradients, glass/blur, drop shadows deeper than 1 px, rounded "cards" for everything, all-caps labels, tracked-out eyebrows, decorative numbering, emoji, middle-dot meta strings, arrows appended to links.

---

## 4. Tokens (`tokens.css`)

### 4.1 Color

Base — a cool, slightly blue dark gray, close to what IDE dark themes use. Not pure black; log colors need a mid-dark field to read against.

```css
:root {
  /* surfaces */
  --bg-0: #1b1d21;   /* app background */
  --bg-1: #22252a;   /* panels, table rows */
  --bg-2: #2a2e34;   /* elevated: inputs, hover rows, drawer */
  --bg-3: #33383f;   /* active/selected, chips */
  --line-0: #2f343b; /* hairline borders */
  --line-1: #3e444d; /* stronger borders, focus rings base */

  /* text */
  --fg-0: #e6e8eb;   /* primary */
  --fg-1: #aeb4bd;   /* secondary */
  --fg-2: #8f969f;   /* muted: timestamps, hints — raised from #7a828c by the design pass for 4.5:1 on --bg-2 */
  --fg-3: #545b64;   /* disabled controls only — never text a person has to read (2.2:1); readable muted text is --fg-2 */

  /* log levels (viewer text colors) */
  --lvl-v: #9aa3ad;  /* verbose */
  --lvl-d: #7aa6d9;  /* debug */
  --lvl-i: #8fbf7f;  /* info */
  --lvl-w: #d9b94a;  /* warn */
  --lvl-e: #f0736e;  /* error / fatal */

  /* severities (badges, timeline bars, gutter dots) */
  --sev-critical: #ec655d;   /* raised from #e5534b for 4.5:1 as badge text on --bg-1 (task 8.22) */
  --sev-high:     #e8873a;
  --sev-medium:   #d9b94a;
  --sev-low:      #6f8fb0;
  --sev-clean:    #4a5058;

  /* functional */
  --focus: #8fb3e6;          /* focus ring */
  --selection: #2f4a6b;      /* text/row selection */
  --match: #7a6a2a;          /* search match background */
  --match-current: #b39a3a;  /* current match background */
  --danger: #ec655d;         /* destructive buttons/text; raised with --sev-critical */
  --ok: #8fbf7f;
}
```

Contrast: every `--fg-*` on `--bg-0..2` and every `--lvl-*` on `--bg-0` must be ≥ 4.5:1 except `--fg-3` (disabled). The severity and `--danger` colours are text in badges and buttons, so they meet 4.5:1 on `--bg-1` as well. Check and adjust hex values if needed, keeping hue. `--fg-3` never carries text a person has to read: line numbers, axis labels, empty-state sentences, section counts and zero counts are `--fg-2`.

### 4.2 Type

No webfonts. Two system stacks:

```css
--font-ui:   system-ui, -apple-system, "Segoe UI", Roboto, "Helvetica Neue", Arial, sans-serif;
--font-mono: ui-monospace, "JetBrains Mono", "Cascadia Code", "SF Mono", Menlo, Consolas, "DejaVu Sans Mono", monospace;
```

Scale (px / line-height):
```css
--t-xs: 11px/16px;   /* table meta, gutter numbers */
--t-sm: 12.5px/18px; /* body in dense tables, chips, inputs */
--t-md: 14px/20px;   /* default body, buttons */
--t-lg: 16px/22px;   /* section headings */
--t-xl: 20px/26px;   /* page titles */
--t-log: 12.5px/20px;/* viewer rows — fixed 20px row height, do not change */
```

Weights: 400 and 600 only. Headings are 600 at `--t-lg`/`--t-xl`; never larger.

### 4.3 Space, radius, misc

```css
--s-1: 4px; --s-2: 8px; --s-3: 12px; --s-4: 16px; --s-5: 24px; --s-6: 32px;
--r-1: 3px;   /* inputs, buttons, chips */
--r-2: 6px;   /* panels, drawer */
--nav-h: 44px;
--filter-h: 40px;
--gutter-w: 64px;   /* viewer line-number gutter */
--z-drawer: 20; --z-tooltip: 30; --z-overlay: 40;
```

---

## 5. App shell

```
┌────────────────────────────────────────────────────────────────────┐
│ Sift   Submissions   Analysis   Rules   Settings   Mappings    Log out  │ ← nav, 44px, --bg-1, hairline bottom
├────────────────────────────────────────────────────────────────────┤
│                                                                    │
│  page content, full width, padding --s-4                           │
│                                                                    │
└────────────────────────────────────────────────────────────────────┘
```

- Wordmark "Sift" is plain text, `--t-md` 600, `--fg-0`, beside the logo (11.16): a beetle drawn from log lines (`#i-logo`, a 24-unit symbol) on the accent tile. Each body row is two segments split down the middle, like a wing seam or a timestamp and its message. The head line is `--logo-found`: amber in light and dark, the tile's ink in high contrast. `static/logo.svg` is the same mark on its tile, as one file: the browser tab's icon and the README's header.
- Nav items `--t-md`, `--fg-1`; current item `--fg-0` with a 2 px bottom border in `--fg-0`. No pill backgrounds.
- No sidebar. No footer. No breadcrumbs — page titles carry context.
- Page title row: title at `--t-xl` left, primary actions right. Everything left-aligned; never centered.

---

## 6. Components (`components.css`)

Class names are contractual.

### Buttons `.btn`
- Default: `--bg-2` background, `--line-1` border, `--fg-0` text, `--r-1`, height 30 px, padding 0 `--s-3`, `--t-md`.
- `.btn-primary`: `--bg-3` background, `--fg-0` border 1 px, 600 weight. Primary is stronger by contrast, not by color.
- `.btn-danger`: transparent background, `--danger` text and border; filled `--danger` only on hover.
- `.btn-quiet`: no border, `--fg-1` text; for row actions.
- `.btn-sm`: height 24 px, `--t-sm`.
- States: hover lightens background one step; focus ring 2 px `--focus` offset 1 px; disabled `--fg-3` text, no hover.

### Inputs `.input`, `.select`, `.search`
- `--bg-2`, `--line-1` border, `--fg-0` text, height 30 px, `--r-1`. Focus ring as buttons. `.search` has a leading magnifier icon and a trailing clear (×) when non-empty.
- Regex/case toggles inside the search box are small `.toggle` letters: `.*` and `Aa`, active state `--bg-3` with `--fg-0`.

### Chips `.chip`
- Removable filter values and level toggles. Height 24 px, `--bg-3`, `--r-1`, `--t-sm`. Level chips are single letters `V D I W E` in their `--lvl-*` color; inactive = `--fg-3` text and `--bg-1`.

### Badges `.badge`
- `.badge-sev-critical|high|medium|low|clean`: 1 px border in the severity color, text in the severity color, transparent background, `--t-xs`, height 18 px. Never filled.
- `.badge-status-queued|parsing|ready|failed|message`: same shape; `ready` uses `--fg-2`, `failed` uses `--danger`, `parsing` shows a 12 px spinner; `message` reads *message only*, `--fg-2` on no fill inside a `--line-1` hairline (task 13.4).
- `.badge-count`: number in `--fg-1`, e.g. "3 crashes". Zero is rendered as `--fg-2` "0" (dimmer than `--fg-1`, still readable), never hidden, so columns align.

### Tables `.table`
- Full width, `--t-sm`, header `--fg-2` 600, row height 32 px, hairline `--line-0` between rows, hover `--bg-2`, selected `--bg-3`. Numeric columns right-aligned in `--font-mono`. No zebra striping. No outer border.

### Tabs `.tabs`
- Horizontal, `--t-md`, `--fg-1`, active `--fg-0` with 2 px bottom border. Tab labels carry counts in `--fg-2`: `Events 2`.

### Panels `.panel`
- `--bg-1`, `--line-0` 1 px border, `--r-2`, padding `--s-4`. Used for the header card on the submission page and for the analysis summary. Not used for lists.

### Drawer `.drawer`
- Right side, 480 px, `--bg-2`, hairline left border, `--z-drawer`, slides in ≤ 150 ms, `Esc` closes, focus trapped. Header: title + close.

### Tooltip `.tooltip`
- `--bg-3`, `--fg-0`, `--t-xs`, `--r-1`, padding `--s-1 --s-2`, no arrow, appears after 300 ms.

### Notice `.notice`
- Inline single-line message. `.notice-error` left border 2 px `--danger`; `.notice-ok` `--ok`; `.notice-info` `--fg-2`. Text `--t-sm`. Dismissible with ×. Never a toast in a corner — notices appear where the action happened.

### Empty state `.empty`
- `--fg-1` sentence plus one button. Left-aligned inside the region that is empty. No illustration.

### Dropzone `.dropzone`
- Dashed 1 px `--line-1` border, `--r-2`, min-height 96 px, text "Drop report zips here or choose files". Drag-over: border `--fg-1`, background `--bg-2`. Below it, `.upload-row`s: filename, size, thin 2 px progress bar in `--fg-1`, then result (link "Open" or the rejection sentence in `--danger`).

### Keyboard overlay `.kbd-overlay`
- Opened with `?`. Centered panel listing shortcuts; keys rendered in `.kbd` (mono, `--bg-3`, `--r-1`, 1 px border).

---

## 7. Screens

Real content from the mock is used below; reuse it in the mockups.

### 7.1 Login (`login.html`)

```
┌──────────────────────────────────────────────┐
│                                              │
│      Sift                                    │
│      Password                                │
│      [•••••••••••••••••••••••••]             │
│      [ Sign in ]                             │
│      ┌ Wrong password. 3 attempts left. ┐    │  ← .notice-error, only on error
│                                              │
└──────────────────────────────────────────────┘
```
Vertically centered block, max-width 320 px, left-aligned within. No marketing text. Rate-limited state: "Too many attempts. Try again in 14 minutes." and the button disabled.

### 7.2 Submissions (`submissions.html`) — home

```
┌ Submissions                                              [ Upload reports ] ┐
│                                                                             │
│  By upload date | By log date        7d  30d  90d  All        ‹ Sep 2026 › │  ← .timeline-toolbar
│  ┌───────────────────────────────────────────────────────────────────────┐  │
│  │ ▇                                                                     │  │
│  │ ▇   ▇         ▇▇                        ▇                             │  │  ← .timeline canvas, 160px tall
│  │ ▇▇  ▇▇  ▇   ▇▇▇▇  ▇   ▇▇  ▇  ▇▇  ▇▇▇   ▇▇  ▇   ▇                      │  │     stacked: clean/low/medium/high/critical
│  │ 3   5   7   9   11  13  15  17  19  21  23  25  27  29  31            │  │
│  └───────────────────────────────────────────────────────────────────────┘  │
│  Selected: Sep 12 – Sep 18 · 41 submissions   [Clear]                       │
│                                                                             │
│  [Search message or filename] [Platform ▾] [Version ▾] [OS ▾] [Device ▾] [Severity ▾] [Reason ▾] │ ← .filter-bar, 40px
│                                                                             │
│  Uploaded        Device            OS           App     Span        Crash Err Exc  Status    │
│  ─────────────────────────────────────────────────────────────────────────  │
│  Sep 18 14:02    Google Pixel 4a   Android 11   5.24.7  Oct 3–5 ·2d  0    0   1   ready   [critical]│
│  Sep 18 13:47    Apple iPhone 12   iOS 15.1     5.24.7  Oct 4–5 ·1d  1    2   3   ready   [critical]│
│  Sep 18 11:20    …                                                                    │
│   "Attachments keep failing to download on wifi"   ← user message, --fg-1, indented under its row, 1 line, truncated
│                                                                             │
│  1–50 of 41 · [Older]                                                       │
└─────────────────────────────────────────────────────────────────────────────┘
```

- "Upload reports" opens the dropzone as a top-of-page section (not a modal) so uploads and the list coexist; it stays open until closed.
- Clicking a bar selects that day; dragging selects a range; the selection is drawn as a translucent `--selection` band on the canvas and echoed in the "Selected:" line.
- Severity badge column shows `worst_severity`. Counts columns use `--font-mono`, right-aligned.
- The Reason select (task 10.2) offers the reasons picked in the Android feedback form that the reports on file carry, and is left out while none does. The filter bar wraps to a second row when its controls do not fit one, at any width; one row stays 40 px.
- Row click opens the submission. A `.btn-quiet` trash icon at row end deletes after a confirm notice inline ("Delete this submission and its files? [Delete] [Keep]").
- Empty state (no submissions): "No reports yet. Drop a zip to get started." The upload section is already open on first run and the title row has its Upload button, so the empty state carries no third one (task 8.22). Timeline shows an empty axis, not hidden.
- The Kind select (task 13.4) keeps the reports that hold only the tester's message apart: *reports with logs* (the default), *messages only (N)*, *reports and messages*. It is left out while no such report is on file. A message row names its file for a device and shows the *message only* badge, its message below it. When the reports with logs are none, the empty state says how many message-only reports there are, with *Show messages only*.
- Error state: a `failed` row shows `failed` badge and, below it, "Could not parse LOGGER section: line 4021 did not match grammar" with `[Retry]`.

### 7.3 Submission (`submission.html`) — the viewer

```
┌ ‹ Submissions    Google Pixel 4a · Android 11 · Signal 5.24.7               [Download log] [Rescan] [Delete] ┐
│ ┌ panel ────────────────────────────────────────────────────────────────────────────────────────────────┐ │
│ │ Uploaded Sep 18 14:02   Log span Oct 5 13:10 – 13:19 EDT (UTC−4)   149,213 lines · 121,004 entries   │ │
│ │ Crashes 0   Errors 0   Exceptions 1   Locale en_US   Installed 87 days   playProdRelease              │ │
│ │ Spans an update 5.24.6 → 5.24.7   (when the lines carry more than one version; 5.24.7 links its first line) │ │
│ │ "Attachments keep failing to download on wifi"                                                       │ │
│ └──────────────────────────────────────────────────────────────────────────────────────────────────────┘ │
│  Log   Logcat   Events 2   Sections   Jobs 3   Metrics                                                    │
│ ┌─ viewer toolbar ──────────────────────────────────────────────────────────────────────────────────────┐ │
│ │ [V][D][I][W][E]  Tags: [JobRunner ×][AttachmentDownloadJob ×] [+]  Thread [any ▾]  Version [any ▾]     │ │
│ │ [🔍 Search in log            .* Aa]  3 matches (1 hidden)  ‹ ›     812 of 121,004 entries   [Events ▸] │ │
│ └───────────────────────────────────────────────────────────────────────────────────────────────────────┘ │
│  ┌gutter┐                                                                                                 │
│  │ 4019 │ 13:12:41.093 [25] I AttachmentDownloadJob: [JOB::b8e2…] Downloading attachment for message 1204 │
│  │●4020 │ 13:12:44.517 [25] W AttachmentDownloadJob: Experienced exception while trying to download…   ▸ +3 frames │
│  │●4024 │ 13:12:44.519 [25] W JobRunner: [JobRunner-2] Job failed with a retryable exception. Retrying… │
│  │ 4025 │ 13:13:02.114 [main] I MessageSender: Sending message 1205 to RecipientId::42 (sealed sender)   │
│  │      │                                                                                                 │
│  └──────┘                                                                                                 │
└───────────────────────────────────────────────────────────────────────────────────────────────────────────┘
```

- The title's app name is the `SIFT_APP_NAME` setting (default `Signal`, task 10.7), so a fork shows its own name without a code change.
- The panel is collapsible (chevron) and remembers its state per session so the viewer can take the full height.
- "Spans an update" (task 10.5) lists the app versions the log's lines carry, in the order they first wrote, joined by →; each version after the first links to `?line=N`, the first line it wrote, where the viewer opens with the cursor on it. The Version select offers the same versions before the first window of lines arrives.
- The viewer region fills the remaining viewport height; the page itself does not scroll — only the viewer does.
- "Events ▸" toggles a right-side list (not a drawer; it docks and narrows the viewer to keep both visible): each event = severity badge, kind, summary, line number; click scrolls the viewer; dismissed events shown when "Show dismissed" is on, in `--fg-3`.
- File tabs (task 13.2): a report whose upload joined two or more logs (on iOS the rolled main-app files and the notification and share extensions) has a row of tabs between the Log tab and the viewer toolbar, one per log. Each is named for what wrote the log — *Main app*, *Notifications*, *Share extension* — then, after a middle dot in `--fg-2` at weight 400, when its first line was written in the log's own zone (*Main app · Sep 4 09:12*; seconds when two tabs would read alike). The file's name and line count are its tooltip; **All files** sits at the far end. The selected tab joins the viewer's frame: `--bg-1`, no bottom border, a 2 px `--accent` line along its top edge and weight 600; the others sit back on `--bg-2`. Each tab is a log of its own: the count, search, Filters panel, row menu, docked Events panel and `]`/`[` cover its lines alone, and the address carries `?file=N` (or `all`). A report of one log has no row at all. The row is a tablist: the arrows, Home and End move along it; on a phone it scrolls sideways.
- Logcat tab reuses the viewer with the LOGCAT stream; marker lines `--------- beginning of main` render in `--fg-2` italic, full width. The tab exists only for submissions that have a LOGCAT stream (Android). iOS submissions show no Logcat tab — absent, not disabled.
- Sections tab: a left list of section titles (SYSINFO … BLOCKED THREADS) and a right pane showing either a two-column key/value table or raw monospace text.
- Jobs tab: table of jobs with constraints inline; the job id is a `.id-token` (see §8).
- Metrics tab: nested table (event → splits) with p50/p90/p99 in mono.

### 7.4 Analysis (`analysis.html`)

```
┌ Analysis                                                                          ┐
│ [Platform ▾] [Last 30 days ▾] [Version ▾] [OS ▾] [Device ▾]  [ ] Show muted        │
│                                                                                    │
│ ┌ panel ───────────────────────────────────────────────────────────────────────┐   │
│ │ 41 submissions    7 with crashes    Crashes 9    Errors 63    Exceptions 118  │   │  ← numbers --t-xl mono, labels --t-sm --fg-2 beneath
│ └──────────────────────────────────────────────────────────────────────────────┘   │
│                                                                                    │
│ Recurring problems                                     by files | by occurrences   │
│  Files  Total  Lvl  Tag                     Signature                              │
│  ─────────────────────────────────────────────────────────────────────────────     │
│   31    2,140   W   SignalWebSocket         [identified] Disconnected. Reconnecting in <dur>.      [mute] │
│   18      44    W   AttachmentDownloadJob   exc: PushNetworkException <- SocketTimeoutException @ …retrieveAttachment │
│    7       9    E   AndroidRuntime          FATAL EXCEPTION: main …                                 │
│                                                                                    │
│ Exceptions                              Tags                       By version       │
│  (same table shape, is_exception only)   Tag / files / total        Version  Subs  Crash  Err  Exc │
│                                                                     5.24.7   30    6     41   90   │
│                                                                     5.24.6   11    3     22   28   │
└────────────────────────────────────────────────────────────────────────────────────┘
```

- Signature text is `--font-mono`, `--t-sm`, single line, truncated with title tooltip. Placeholders like `<dur>` and `<n>` are shown in `--fg-2` so real text stands out.
- Level column uses the `--lvl-*` color for the letter.
- Muted rows (when shown) are `--fg-3` with an "unmute" action.
- Clicking a version row filters the page. Clicking a signature opens §7.5.

### 7.5 Signature (`signature.html`)

Title = the exception's class, else the normalized message's first literal words, else the tag (a ProGuard build's tag is "p") + level badge; the tag is a row of the panel (task 8.22). Panel: sample raw line (mono, wrapped), normalized form, tag, total/files/first/last seen, one mute button with its note field (the title row holds only Unmute). Two small tables: by line version (the version written on each occurring line, named apart from the report's own Version filter), by device. Then the submission list (same columns as §7.2) where each row has "Open at line 4020".

### 7.6 Rules (`rules.html`)

```
┌ Rules                                              [ Apply to existing submissions ] [ New rule ] ┐
│  On   Severity   Name                       Kind        Scope   Match                     │
│  ───────────────────────────────────────────────────────────────────────────────────     │
│  [x]  critical   Java crash                 crash       both    tag AndroidRuntime, msg FATAL EXCEPTION   built-in [Clone] │
│  [x]  high       Exception with stack       exception   logger  has stack                            built-in [Clone] │
│  [ ]  low        Job failed                 rule        logger  tag JobRunner, msg Job failed         built-in [Clone] │
│  [x]  medium     CDN 5xx                    rule        logger  msg cdn.*HTTP 5\d\d                   [Edit] [Delete] │
└──────────────────────────────────────────────────────────────────────────────────────────┘
```

Rule editor is an inline form row (not a modal) under the table: name, kind, scope, severity, levels (chips), tag regex, message regex, except messages (with the hint "The rule never fires on a message this matches."), has-stack (any/yes/no), match continuations, min count, Save/Cancel. Regex errors appear as `.notice-error` under the field with the compiler message. "Apply to existing submissions" shows a progress notice "Rescanning 41 submissions… 12 done" that updates in place.

### 7.7 Settings (`settings.html`)

Two-column key/value table of effective configuration (password shown as `••••`), storage usage (database, files, submissions, signatures, events), version and build. Buttons: "Rescan all", "Rebuild missing indexes". No forms — config is environment-only and the page says so in one sentence.

### 7.8 Mappings (`mappings.html`, task 13.1)

The admin's tab after Settings, icon `i-map`. A `.panel` "Upload a mapping" (max 760px) holds a two-column form: *App version* (a mono `.input` with a datalist of every version, prefilled with the newest that has no mapping, and a row of mono `.chip` buttons, one per version without a mapping with its report count; the chosen one is `aria-pressed`) and *Mapping file* (a file input, hint "mapping.txt as the build wrote it, gzipped, or zipped · up to 1 GB"), then *Upload mapping* (`.btn-primary`). Below, *Versions*: a `.table` in a `.table-wrap` — Version, Reports, Mapping (file name in mono, then dim "· classes · size · compiler · time by name", or a "no mapping" badge), Translated ("✓ n of m" in `--ok`, a spinner while pending, "· k failed" in `--danger` with the sentence under it), and actions shown always (as on Rules): *Upload for v* or a *Delete* disclosure that asks once. The table polls `GET /mappings/table` every 2 s while a retrace runs. One column at phone width.

The report page: the header's facts gain *Names · from the mapping for v* (a link to Mappings), and the viewer toolbar *Names* (`i-map`, `aria-pressed`) before *Wrap*, only when the report has a mapping. A mapped tag cell reads the class's simple name; its title says which letters it stands for.

---

## 8. Log viewer — exact rendering

This is the part that must be pixel-careful.

```
.viewer            fills available height; --bg-0; overflow-y: auto; font: var(--t-log) var(--font-mono)
.viewer .spacer    height = matched × 20px
.row               display:flex; height:20px; white-space:pre; align-items:center
.row.sel           background: var(--selection)
.row:hover         background: var(--bg-1)
.n                 width: var(--gutter-w); text-align:right; padding-right:8px; color: var(--fg-2); user-select:none
.n .dot            6px circle before the number, color = severity; absent when no event
.ts                color: var(--fg-2); margin-right:8px         /* time only by default: 13:12:44.517; full date on hover title */
.thr               color: var(--fg-2); width: 6ch; margin-right:8px   /* [25] or [main]; 6ch so [main] stays pre-aligned */
.lvl               width: 1ch; margin-right:8px; font-weight:600; color = --lvl-* by class .lvl-V … .lvl-E
.tag               color: inherit from level, opacity .85; margin-right:4px; after it a ":" in --fg-2
.tag-name          inside .tag: " (UpdateApkJob)", the name the report's stack frames give an obfuscated tag (10.3); --fg-2
.msg               color = --lvl-* by class; overflow hidden; text-overflow: ellipsis   /* wrap toggle available */
.frame             continuation/stack rows: .msg gets padding-left 4ch and opacity .75
.fold              chevron + "+3 frames" in --fg-2 at end of a folded entry; click expands in place
.hit               background: var(--match); .hit.cur background: var(--match-current); color: var(--bg-0)
.id-token          JOB::… and RecipientId::… rendered as inline buttons: dotted underline, same color as text; hover --bg-2
.marker            logcat buffer markers: color --fg-2, font-style italic
```

Level coloring applies to the level letter, tag, and message together — exactly like Android Studio. Timestamps and thread stay `--fg-2` regardless of level. Verbose lines are `--lvl-v` (slightly dimmer than `--fg-0`) so that I/W/E pop.

The line-number gutter is always visible and its width fixed so rows never shift when filters change. Selected rows copy as raw text.

Keyboard: `j`/`k` or arrows move the cursor row; `]`/`[` next/previous event; `Enter` on a folded row expands; `/` focuses search; `Esc` clears search/selection; `1`–`5` toggle V–E; `w` toggles wrap; `?` opens the overlay.

---

## 9. Timeline — exact rendering

- Canvas, 160 px tall, full width, `--bg-1` field with a 1 px `--line-0` border, no rounded corners.
- Each bucket is a column; bars are stacked bottom-up in order clean → low → medium → high → critical using `--sev-*`. Bar width fills the column minus a 2 px gap; minimum bar width 3 px; when the day columns would not fit the width the axis switches to weeks — the server aggregates (`bucket=week`, chosen from the canvas width the client sends; client-side aggregation is not allowed), week labels read "Sep 1" and the tooltip "Week of Sep 1 · …"; the newest bucket is always drawn (8.20).
- Y axis: no ticks; a single faint line at the max value with the number at its right end in `--t-xs` `--fg-2`. Date labels are `--fg-2` too.
- X axis: date labels every k-th bucket so labels never overlap; month boundaries get a slightly stronger tick.
- Hover: column highlights with `--bg-2`; tooltip shows "Sep 14 · 6 submissions · 1 critical, 2 high, 3 clean".
- Selection band: `--selection` at 50% alpha across selected columns.
- Mode toggle "By upload date | By log date" is a two-segment control (`.seg`), left of the range buttons.
- Empty: the axis and field render with "No submissions in this range" centered in `--fg-2`.
- Reduced motion: no transitions at all on the canvas.

---

## 10. States and copy

| Situation | Copy |
|---|---|
| Upload in progress | "Uploading 12 of 20…" per-row bars |
| Upload rejected (dup) | "Already uploaded on Sep 12 — Open" |
| Upload rejected (type) | What the file is, then the fix (11.7): "This file is a PNG image, not a debug log. In the app, send the debug log (Submit debug log on Android, Share debug log on iOS) and upload the zip it makes, as it is." — "This file does not look like an Android or iOS debug log." only for bytes nothing names |
| Upload kept as message only (13.4) | "Message only, no log — Open"; the import's summary says "5 added (3 message only), …" |
| Message-only report page | File, platform and the quote; "This report holds only the tester's message: the app sent it without a debug log, so there is nothing to read or analyse." No tabs, no Download, no Rescan |
| Parsing | badge `parsing`, row says "Parsing…" |
| Parse failed | "Could not parse LOGGER section: line 4021 did not match grammar" + Retry |
| No events | "No problems detected." (viewer events panel) |
| All events dismissed | "2 dismissed events hidden — Show" |
| Search no match | "No matches" (never "0 results found") |
| Filters hide every entry | "No entries match these filters. — Clear filters" in the grid, the count still "0 of 340 entries" |
| Upload rejected (damaged) | "Could not extract the log: the file is damaged or incomplete. Export the report again and upload it." — a zip or gzip cut short |
| Parse interrupted twice | "Parsing this log was interrupted twice by the service stopping, so Sift set it aside. Retry to parse it once more; …" + Retry — never blames the log |
| Search hidden by filter | "3 matches, 1 hidden by filters — Show all" |
| Rescan running | "Rescanning 41 submissions… 12 done" |
| Rules saved | "Saved. Apply to existing submissions to update past reports." |
| Delete confirm | "Delete this submission and its files? [Delete] [Keep]" |
| Session expired | login page with "Signed out after inactivity." |

Buttons: Upload reports · Sign in · Log out · Download log · Rescan · Delete · Keep · Retry · Mute · Unmute · Dismiss · Restore · New rule · Save · Cancel · Clone · Apply to existing submissions · Rebuild missing indexes.

---

## 11. Accessibility

- All interactive elements keyboard reachable in DOM order; focus ring `--focus` 2 px visible everywhere, including canvas (focused canvas shows a 2 px ring and supports ←/→ to move selection, Shift+←/→ to extend).
- Color never carries meaning alone: severity badges have text; level chips have letters; timeline tooltip spells counts.
- Contrast per §4.1. Test `--lvl-w` on `--bg-0` specifically; adjust lightness if under 4.5:1.
- `prefers-reduced-motion`: disable the drawer slide and fold animation.
- Viewer rows are `div`s with `role="row"` inside `role="grid"`; line number cells `role="rowheader"`.

---

## 12. Handoff notes for Claude Code

- `tokens.css` + `components.css` become `internal/web/static/app.css` (concatenated; keep the two sections commented).
- Each screen's HTML maps to one template; regions that htmx swaps are marked in the mockup with `data-fragment="submissions-list"` etc. Use these ids: `timeline`, `upload`, `submissions-list`, `events-list`, `sections-pane`, `signatures-list`, `rules-list`, `rule-editor`, `job-status`.
- The viewer rows in the mockup are static examples of the DOM that `viewer.js` must generate; match class names exactly.
- Icons: provide all inline SVGs in one `icons.html` sprite block using `<symbol id="i-…">`.
