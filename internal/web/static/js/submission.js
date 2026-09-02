// submission.js — page behaviour for /submissions/{id}: tabs, header
// collapse, local time rendering, notices, and the viewer bootstrap.
// No framework; ES module; nothing here builds HTML from strings.
import { Viewer } from "./viewer.js";

const $ = (sel, root = document) => root.querySelector(sel);
const $$ = (sel, root = document) => Array.from(root.querySelectorAll(sel));

// ---- local time: the server renders UTC; show the browser's zone ----
for (const t of $$("time[data-local]")) {
  const ms = Number(t.getAttribute("datetime"));
  if (!ms) continue;
  const d = new Date(ms);
  t.textContent = d.toLocaleString(undefined, { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit" });
  t.title = d.toISOString();
}

// ---- notices: × and Keep buttons remove the notice they sit in ----
document.addEventListener("click", (e) => {
  const btn = e.target.closest("[data-notice-dismiss]");
  if (btn) btn.closest(".notice")?.remove();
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
const viewerEl = $("#viewer");
if (viewerEl) {
  let data = {};
  try { data = JSON.parse($("#viewer-data")?.textContent || "{}"); } catch {}
  viewer = new Viewer({
    root: viewerEl,
    wrap: $("#viewer-wrap"),
    toolbar: $("#viewer-toolbar"),
    submission: viewerEl.dataset.submission,
    section: viewerEl.dataset.section,
    threads: data.threads || {},
    events: data.events || [],
    appVersion: data.appVersion || "",
  });
  // events in the docked panel and the Events tab both jump the viewer
  document.addEventListener("click", (e) => {
    const ev = e.target.closest(".event[data-line]");
    if (!ev) return;
    const section = ev.dataset.section === "1" ? "logcat" : "logger";
    showTab(section === "logcat" ? "logcat" : "log", true);
    viewer.jumpToLine(Number(ev.dataset.line), section);
    for (const x of $$(".event")) x.classList.toggle("sel", x.dataset.event === ev.dataset.event);
  });
  // id tokens in the Jobs tab open the related drawer in the log
  document.addEventListener("click", (e) => {
    const tok = e.target.closest("[data-id-token]");
    if (!tok || tok.closest("#viewer")) return;
    showTab("log", true);
    viewer.openRelated(tok.dataset.idToken);
  });
}
