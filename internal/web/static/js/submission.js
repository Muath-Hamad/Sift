// submission.js — page behaviour for /submissions/{id}: tabs, header
// collapse, notices, and the viewer bootstrap. Local times are time.js's.
// No framework; ES module; nothing here builds HTML from strings.
import { Viewer } from "./viewer.js";
import "./time.js"; // local times, one format on every page (8.22)

const $ = (sel, root = document) => root.querySelector(sel);
const $$ = (sel, root = document) => Array.from(root.querySelectorAll(sel));

// ---- notices: × and Keep buttons remove the notice they sit in ----
// Removing the notice drops the focused button with it; focus then falls
// to <body> (8.18 n10). Keep on the delete confirmation goes back to the
// Delete button that asked; any other notice to the log viewer.
document.addEventListener("click", (e) => {
  const btn = e.target.closest("[data-notice-dismiss]");
  if (!btn) return;
  const notice = btn.closest(".notice");
  const confirm = notice?.getAttribute("role") === "alertdialog";
  notice?.remove();
  if (document.activeElement && document.activeElement !== document.body) return;
  const back = confirm ? $('button[hx-get$="/delete-confirm"]') : $("#viewer");
  if (back && back.offsetParent !== null) back.focus({ preventScroll: true });
});

// ---- events tab: keep focus through a dismiss or restore (8.18 n10) ----
// The action swaps the whole tab, taking the focused button with it. Put
// focus on the same row's action, or the row now in its place, or the
// tab's own button.
let eventsFocus = null;
document.body.addEventListener("htmx:beforeRequest", (e) => {
  const elt = e.detail?.elt;
  if (!elt || !elt.closest || !elt.closest("#events-tab")) return;
  const row = elt.closest("[data-event-row]");
  const rows = $$("#events-tab [data-event-row]");
  eventsFocus = { id: row?.dataset.eventRow, index: row ? rows.indexOf(row) : 0 };
});
document.body.addEventListener("htmx:afterSettle", () => {
  if (!eventsFocus) return;
  const f = eventsFocus;
  eventsFocus = null;
  if (document.activeElement && document.activeElement !== document.body) return;
  const rows = $$("#events-tab [data-event-row]");
  const row = rows.find((r) => r.dataset.eventRow === f.id) || rows[Math.min(f.index, rows.length - 1)];
  const target = row?.querySelector(".event-actions .btn") || $("#events-tab .foot .btn") || $("#events-tab-button");
  target?.focus({ preventScroll: true });
});

// ---- docked events panel: keep focus through "Show more events" (9.7 N4) ----
// The button swaps itself for the next page of rows; the reader's focus
// went with it to <body>. It lands on the first row the page added, or on
// the next "Show more", or on the panel's first row.
let panelMore = null;
document.body.addEventListener("htmx:beforeRequest", (e) => {
  const elt = e.detail?.elt;
  if (!elt || !elt.closest || !elt.closest(".events:not(#events-tab) .events-more")) return;
  const panel = elt.closest(".events");
  panelMore = { panel, count: panel.querySelectorAll(".event").length };
});
document.body.addEventListener("htmx:afterSettle", () => {
  if (!panelMore) return;
  const { panel, count } = panelMore;
  panelMore = null;
  if (document.activeElement && document.activeElement !== document.body) return;
  const rows = panel.querySelectorAll(".event");
  const target = rows[count] || panel.querySelector(".events-more button") || rows[0];
  target?.focus({ preventScroll: true });
});

// ---- header panel collapse, remembered per submission for the session ----
const panel = $("#header-panel");
if (panel) {
  const key = "sift.header." + panel.dataset.submission;
  const btn = $("[data-collapse]", panel);
  const apply = (collapsed) => {
    panel.classList.toggle("collapsed", collapsed);
    btn.setAttribute("aria-expanded", String(!collapsed));
    btn.setAttribute("aria-label", collapsed ? "Expand header" : "Collapse header");
    const use = btn.querySelector("use");
    if (use) use.setAttribute("href", collapsed ? "#i-chevron-down" : "#i-chevron-up");
  };
  let collapsed = false;
  try { collapsed = sessionStorage.getItem(key) === "1"; } catch {}
  apply(collapsed);
  btn.addEventListener("click", () => {
    collapsed = !collapsed;
    apply(collapsed);
    try { sessionStorage.setItem(key, collapsed ? "1" : "0"); } catch {}
  });
}

// ---- tabs ----
const tabs = $$("#tabs [role=tab]");
const panels = $$("[data-panel]");
let viewer = null;

function showTab(name, push) {
  for (const t of tabs) t.setAttribute("aria-selected", String(t.dataset.tab === name));
  for (const p of panels) {
    const owns = p.dataset.panel === name || p.dataset.panelAlt === name;
    p.hidden = !owns;
  }
  if (name === "log" || name === "logcat") {
    viewer?.setSection(name === "logcat" ? "logcat" : "logger");
  }
  const url = new URL(location.href);
  if (name === "log") url.searchParams.delete("tab"); else url.searchParams.set("tab", name);
  if (push) history.replaceState(null, "", url);
}
for (const t of tabs) t.addEventListener("click", () => showTab(t.dataset.tab, true));

// ---- sections tab: vertical list selects a body ----
const sectionList = $(".section-list");
if (sectionList) {
  sectionList.addEventListener("click", (e) => {
    const b = e.target.closest("[data-section]");
    if (!b) return;
    for (const x of $$("[data-section]", sectionList)) x.setAttribute("aria-selected", String(x === b));
    for (const body of $$("[data-section-body]")) body.hidden = body.dataset.sectionBody !== b.dataset.section;
  });
}

// ---- viewer ----
let data = {};
const viewerEl = $("#viewer");
if (viewerEl) {
  try { data = JSON.parse($("#viewer-data")?.textContent || "{}"); } catch {}
  viewer = new Viewer({
    root: viewerEl,
    wrap: $("#viewer-wrap"),
    toolbar: $("#viewer-toolbar"),
    submission: viewerEl.dataset.submission,
    section: viewerEl.dataset.section,
    threads: data.threads || {},
    appVersion: data.appVersion || "",
  });
  // events in the docked panel and the Events tab both jump the viewer
  document.addEventListener("click", (e) => {
    const ev = e.target.closest("[data-event][data-line]");
    if (!ev) return;
    const section = ev.dataset.section === "1" ? "logcat" : "logger";
    showTab(section === "logcat" ? "logcat" : "log", true);
    viewer.jumpToLine(Number(ev.dataset.line), section);
    for (const x of $$("[data-event]")) x.classList.toggle("sel", x.dataset.event === ev.dataset.event);
  });
  // id tokens in the Jobs tab open the related drawer in the log
  document.addEventListener("click", (e) => {
    const tok = e.target.closest("[data-id-token]");
    if (!tok || tok.closest("#viewer")) return;
    showTab("log", true);
    viewer.openRelated(tok.dataset.idToken);
  });
}

// ---- events tab, dismiss (5.6) ----
// "Show" beside the docked panel's hidden count opens the Events tab,
// where dismissing and restoring happen.
document.addEventListener("click", (e) => {
  const b = e.target.closest("[data-goto-tab]");
  if (b) showTab(b.dataset.gotoTab, true);
});

// A dismiss or restore answers with HX-Trigger: submission-updated and a
// payload naming the one event that changed, whether the default view now
// shows it, and that view's counts. The gutter and the docked panel were
// rendered before the change, so they are brought up to date here rather
// than by reloading the page (8.19: the payload no longer lists every
// shown event, which grew with the log).
document.body.addEventListener("submission-updated", (e) => {
  const d = e.detail || {};
  if (d.event === undefined) return;
  viewer?.setEventShown(String(d.event), !!d.shown);
  // a panel listing one log of several counts that log alone (13.2), so
  // the server draws it again rather than it taking the report's numbers
  if (viewer?.state.file) viewer.loadEventsPanel();
  else updateEventsPanel(String(d.event), !!d.shown, d);
});

// updateEventsPanel re-states the docked list beside the viewer: the row
// of the event that changed is hidden or shown, and the head count and
// foot sentence are rewritten from the server's numbers.
function updateEventsPanel(id, shown, d) {
  const panel = $("#viewer-wrap .events");
  if (!panel) return;
  const row = $(`.event[data-event="${CSS.escape(id)}"]`, panel);
  if (row) row.hidden = !shown;
  const n = Number(d.default_count) || 0;
  const count = $(".events-head .mono", panel);
  if (count) {
    count.textContent = String(n);
    count.classList.toggle("dim", n === 0);
  }
  const sentences = [];
  if (d.hidden_dismissed) sentences.push(`${d.hidden_dismissed} dismissed ${d.hidden_dismissed === 1 ? "event" : "events"} hidden`);
  if (d.hidden_muted) sentences.push(`${d.hidden_muted} ${d.hidden_muted === 1 ? "event" : "events"} on muted signatures hidden`);
  let foot = $(".foot", panel);
  if (!sentences.length) {
    foot?.remove();
    return;
  }
  if (!foot) {
    foot = document.createElement("div");
    foot.className = "foot";
    panel.appendChild(foot);
  }
  foot.textContent = "";
  for (const s of sentences) {
    const span = document.createElement("span");
    span.textContent = s;
    foot.appendChild(span);
  }
  const show = document.createElement("button");
  show.className = "btn btn-quiet btn-sm";
  show.type = "button";
  show.dataset.gotoTab = "events";
  show.textContent = "Show";
  foot.appendChild(show);
}
