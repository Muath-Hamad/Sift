// shell.js — what every page shares (task 11.1, the redesign):
//
//   * the theme menu in the app bar: System, Light, Dark, High contrast,
//     kept in this browser; theme.js applies it before the first paint;
//   * the command palette (Ctrl+K, ⌘K, or the "Search or jump to…" button):
//     every page, the common actions and the themes, and, as you type,
//     the reports and signatures that match (GET /api/search);
//   * toasts, "Copy link" buttons, the password field's Show button, and
//     "/" to the page's search box.
//
// Everything is built with createElement: no markup is parsed from text.

import { formatLocal } from "./time.js"; // one way to show a moment (8.22)
import "./controls.js"; // a filter control answers anywhere inside its border (12.3)

const $ = (sel, root = document) => root.querySelector(sel);
const $$ = (sel, root = document) => [...root.querySelectorAll(sel)];
const el = (tag, cls, text) => {
  const e = document.createElement(tag);
  if (cls) e.className = cls;
  if (text != null) e.textContent = text;
  return e;
};
const icon = (name) => {
  const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
  svg.setAttribute("class", "icon");
  svg.setAttribute("aria-hidden", "true");
  const use = document.createElementNS("http://www.w3.org/2000/svg", "use");
  use.setAttribute("href", "#i-" + name);
  svg.appendChild(use);
  return svg;
};
const isMac = /Mac|iPhone|iPad/.test(navigator.platform || navigator.userAgent);
const typing = (t) => t && (t.closest?.("input, textarea, select, [contenteditable='true']") != null);

// ---------------------------------------------------------------- themes

const THEMES = { system: "Match the system", light: "Light", dark: "Dark", contrast: "High contrast" };
const media = (q) => { try { return window.matchMedia(q); } catch { return null; } };

function currentPick() {
  try { return localStorage.getItem("sift-theme") || "system"; } catch { return "system"; }
}

function resolve(pick) {
  if (pick === "light" || pick === "dark" || pick === "contrast") return pick;
  if (media("(prefers-contrast: more)")?.matches) return "contrast";
  return media("(prefers-color-scheme: dark)")?.matches ? "dark" : "light";
}

export function setTheme(pick) {
  if (!THEMES[pick]) pick = "system";
  try { localStorage.setItem("sift-theme", pick); } catch { /* this visit only */ }
  applyTheme(pick);
}

function applyTheme(pick) {
  document.documentElement.setAttribute("data-theme", resolve(pick));
  document.documentElement.setAttribute("data-theme-pick", pick);
  for (const b of $$("[data-theme-choice]")) b.setAttribute("aria-checked", String(b.dataset.themeChoice === pick));
}

applyTheme(currentPick());
for (const q of ["(prefers-color-scheme: dark)", "(prefers-contrast: more)"]) {
  media(q)?.addEventListener?.("change", () => { if (currentPick() === "system") applyTheme("system"); });
}

// ---------------------------------------------------------------- popovers
// A [data-popover] holds a [data-menu-button] and a .menu-pop — the name
// in the top bar, a report's review (task 11.5). Delegated, so a box htmx
// swaps in works the same; a click elsewhere or Esc closes it.
function closePopover(box, refocus) {
  const pop = $(":scope > .menu-pop", box);
  if (!pop || pop.hidden) return;
  pop.hidden = true;
  const b = $(":scope > [data-menu-button]", box);
  b?.setAttribute("aria-expanded", "false");
  if (refocus) b?.focus();
}
document.addEventListener("click", (e) => {
  const btn = e.target.closest("[data-popover] > [data-menu-button]");
  for (const box of $$("[data-popover]")) {
    if (btn?.parentElement === box || (!btn && box.contains(e.target))) continue;
    closePopover(box, false);
  }
  if (!btn) return;
  const pop = $(":scope > .menu-pop", btn.parentElement);
  if (!pop) return;
  const open = pop.hidden;
  pop.hidden = !open;
  btn.setAttribute("aria-expanded", String(open));
  if (open) $("input:not([type=hidden]), textarea, button", pop)?.focus();
});
document.addEventListener("keydown", (e) => {
  if (e.key !== "Escape") return;
  const box = e.target.closest?.("[data-popover]");
  if (box && !$(":scope > .menu-pop", box)?.hidden) { e.preventDefault(); closePopover(box, true); }
});
// A box marked data-popover-blur — the analysis tiles' info pills (task
// 12.5) — also closes when focus leaves it, so tabbing on does not leave
// it open over the next tile. Its .menu-pop takes tabindex="-1", so a
// click on the text keeps focus inside.
document.addEventListener("focusout", (e) => {
  const box = e.target.closest?.("[data-popover-blur]");
  if (box && !box.contains(e.relatedTarget)) closePopover(box, false);
});
// Esc closes one too when a click opened it without focusing its button,
// as Safari's clicks do.
document.addEventListener("keydown", (e) => {
  if (e.key !== "Escape" || e.defaultPrevented) return;
  for (const box of $$("[data-popover-blur]")) closePopover(box, true);
});

// the theme menu
for (const menu of $$("[data-theme-menu]")) {
  const button = $("[data-menu-button]", menu);
  const pop = $(".menu-pop", menu);
  const items = () => $$("[role^='menuitem']", pop);
  const open = (focusFirst) => {
    pop.hidden = false;
    button.setAttribute("aria-expanded", "true");
    const checked = items().find((i) => i.getAttribute("aria-checked") === "true") || items()[0];
    if (focusFirst) checked?.focus();
  };
  const close = (refocus) => {
    pop.hidden = true;
    button.setAttribute("aria-expanded", "false");
    if (refocus) button.focus();
  };
  button.addEventListener("click", () => (pop.hidden ? open(true) : close(false)));
  pop.addEventListener("click", (e) => {
    const b = e.target.closest("[data-theme-choice]");
    if (!b) return;
    setTheme(b.dataset.themeChoice);
    close(true);
  });
  pop.addEventListener("keydown", (e) => {
    const list = items();
    const i = list.indexOf(document.activeElement);
    if (e.key === "Escape") { e.preventDefault(); close(true); }
    else if (e.key === "ArrowDown") { e.preventDefault(); list[(i + 1) % list.length]?.focus(); }
    else if (e.key === "ArrowUp") { e.preventDefault(); list[(i - 1 + list.length) % list.length]?.focus(); }
    else if (e.key === "Tab") close(false);
  });
  document.addEventListener("click", (e) => { if (!pop.hidden && !menu.contains(e.target)) close(false); });
}

// ---------------------------------------------------------------- toasts

let toastBox = null;
export function toast(text) {
  if (!toastBox) {
    toastBox = el("div", "toasts");
    toastBox.setAttribute("role", "status");
    toastBox.setAttribute("aria-live", "polite");
    document.body.appendChild(toastBox);
  }
  const t = el("div", "toast");
  t.appendChild(icon("check"));
  t.appendChild(document.createTextNode(text));
  toastBox.appendChild(t);
  setTimeout(() => t.remove(), 2600);
}
window.siftToast = toast;

async function copyText(text, done) {
  try {
    await navigator.clipboard.writeText(text);
    toast(done);
  } catch {
    toast("Could not copy: the browser refused the clipboard.");
  }
}

document.addEventListener("click", (e) => {
  const b = e.target.closest("[data-copy-link]");
  if (b) { e.preventDefault(); copyText(location.href, "Link copied"); }
  const r = e.target.closest("[data-reveal]");
  if (r) {
    const input = document.getElementById(r.getAttribute("aria-controls"));
    if (!input) return;
    const show = input.type === "password";
    input.type = show ? "text" : "password";
    r.setAttribute("aria-pressed", String(show));
    r.setAttribute("aria-label", show ? "Hide password" : "Show password");
    const use = r.querySelector("use");
    if (use) use.setAttribute("href", show ? "#i-eye-off" : "#i-eye");
    input.focus();
  }
});

// the modifier the palette's shortcut uses here
for (const k of $$("[data-mod-key]")) k.textContent = isMac ? "⌘K" : "Ctrl K";

// "/" focuses the page's own search box, where it has one and the log
// viewer (which uses "/" itself) is not the page
document.addEventListener("keydown", (e) => {
  if (e.key !== "/" || e.ctrlKey || e.metaKey || e.altKey || typing(e.target) || $("#viewer")) return;
  const box = $("[data-page-search]");
  if (box) { e.preventDefault(); box.focus(); box.select?.(); }
});

// ---------------------------------------------------------------- the palette

const palette = {
  root: null, input: null, list: null, items: [], active: -1, lastFocus: null, seq: 0, timer: 0,
};

function staticItems() {
  const out = [];
  for (const a of $$(".nav .nav-links a.nav-item")) {
    const use = a.querySelector("use");
    out.push({ group: "Go to", title: a.textContent.trim(), sub: "Page", icon: (use?.getAttribute("href") || "#i-arrow-right").slice(3), href: a.getAttribute("href"), keys: "page go open" });
  }
  const admin = !!$('.nav a[href="/rules"]');
  if (admin) out.push({ group: "Actions", title: "Upload reports", sub: "Drop or choose debug-log zips", icon: "upload", href: "/?upload=1", keys: "upload add new zip file report" });
  if ($("#viewer")) out.push({ group: "Actions", title: "Show keyboard shortcuts", sub: "The log viewer's keys", icon: "keyboard", run: () => document.dispatchEvent(new CustomEvent("sift:help")), keys: "help keys keyboard shortcuts" });
  out.push({ group: "Actions", title: "Copy link to this page", sub: "With every filter it shows", icon: "link", run: () => copyText(location.href, "Link copied"), keys: "copy link share url" });
  // what the page itself offers, such as a report's review (11.5)
  for (const b of $$("[data-palette-action]")) {
    out.push({ group: "Actions", title: b.dataset.paletteAction, sub: b.dataset.paletteSub || "", icon: b.dataset.paletteIcon || "check", run: () => b.click(), keys: "review reviewed reopen " + b.dataset.paletteAction });
  }
  for (const [pick, name] of Object.entries(THEMES)) {
    out.push({ group: "Theme", title: pick === "system" ? "Theme: match the system" : "Theme: " + name, sub: pick === "contrast" ? "Black and white, bright colours" : "", icon: { system: "monitor", light: "sun", dark: "moon", contrast: "contrast" }[pick], run: () => setTheme(pick), keys: "theme appearance colour color mode " + pick + " " + name });
  }
  const logout = $('.nav form[action="/logout"]');
  if (logout) out.push({ group: "Actions", title: "Log out", sub: "End this session", icon: "logout", run: () => logout.requestSubmit ? logout.requestSubmit() : logout.submit(), keys: "sign out log out logout" });
  const login = $('.nav a[href^="/login"]');
  if (login) out.push({ group: "Actions", title: "Sign in", sub: "As the admin", icon: "login", href: login.getAttribute("href"), keys: "sign in login admin" });
  return out;
}

function matches(item, q) {
  if (!q) return true;
  const hay = (item.title + " " + (item.sub || "") + " " + (item.keys || "")).toLowerCase();
  return q.toLowerCase().split(/\s+/).filter(Boolean).every((w) => hay.includes(w));
}

function buildPalette() {
  const root = el("div", "palette");
  root.hidden = true;
  root.setAttribute("role", "dialog");
  root.setAttribute("aria-modal", "true");
  root.setAttribute("aria-label", "Search or jump to");
  const box = el("div", "palette-box");
  const bar = el("div", "palette-input");
  bar.appendChild(icon("search"));
  const input = el("input");
  input.type = "text";
  input.placeholder = "Search reports, signatures, pages and actions…";
  input.setAttribute("role", "combobox");
  input.setAttribute("aria-expanded", "true");
  input.setAttribute("aria-controls", "palette-list");
  input.setAttribute("aria-autocomplete", "list");
  input.setAttribute("aria-label", "Search or jump to");
  input.autocomplete = "off";
  input.spellcheck = false;
  bar.appendChild(input);
  const esc = el("kbd", "kbd", "esc");
  bar.appendChild(esc);
  const list = el("div", "palette-list");
  list.id = "palette-list";
  list.setAttribute("role", "listbox");
  list.setAttribute("aria-label", "Results");
  const foot = el("div", "palette-foot");
  for (const [k, t] of [["↑↓", "to move"], ["↵", "to open"], ["esc", "to close"]]) {
    const s = el("span");
    s.appendChild(el("kbd", "kbd", k));
    s.appendChild(document.createTextNode(t));
    foot.appendChild(s);
  }
  box.append(bar, list, foot);
  root.appendChild(box);
  document.body.appendChild(root);

  root.addEventListener("mousedown", (e) => { if (e.target === root) closePalette(); });
  input.addEventListener("input", () => refresh());
  input.addEventListener("keydown", (e) => {
    if (e.key === "ArrowDown") { e.preventDefault(); move(1); }
    else if (e.key === "ArrowUp") { e.preventDefault(); move(-1); }
    else if (e.key === "Home" && e.ctrlKey) { e.preventDefault(); select(0); }
    else if (e.key === "Enter") { e.preventDefault(); choose(palette.items[palette.active], e); }
    else if (e.key === "Escape") { e.preventDefault(); closePalette(); }
    else if (e.key === "Tab") { e.preventDefault(); }
  });
  list.addEventListener("click", (e) => {
    const b = e.target.closest(".palette-item");
    if (b) choose(palette.items[Number(b.dataset.i)], e);
  });
  list.addEventListener("mousemove", (e) => {
    const b = e.target.closest(".palette-item");
    if (b && Number(b.dataset.i) !== palette.active) select(Number(b.dataset.i), false);
  });
  Object.assign(palette, { root, input, list });
}

function render(groups) {
  const { list } = palette;
  list.textContent = "";
  palette.items = [];
  let i = 0;
  for (const [name, entries] of groups) {
    if (!entries.length) continue;
    const g = el("div", "palette-group", name);
    g.setAttribute("role", "presentation");
    list.appendChild(g);
    for (const it of entries) {
      const b = el(it.href ? "a" : "button", "palette-item");
      if (it.href) b.href = it.href; else b.type = "button";
      b.id = "palette-opt-" + i;
      b.dataset.i = String(i);
      b.setAttribute("role", "option");
      b.setAttribute("aria-selected", "false");
      b.tabIndex = -1;
      const ic = el("span", "pi-icon");
      ic.appendChild(icon(it.icon || "arrow-right"));
      const text = el("span", "pi-text");
      text.appendChild(el("span", "pi-title", it.title));
      if (it.sub) text.appendChild(el("span", "pi-sub", it.sub));
      b.append(ic, text);
      if (it.hint) b.appendChild(el("span", "pi-hint" + (it.hintClass ? " " + it.hintClass : ""), it.hint));
      list.appendChild(b);
      palette.items.push(it);
      i++;
    }
  }
  if (!palette.items.length) {
    const empty = el("div", "palette-empty", palette.input.value.trim() ? "Nothing matches “" + palette.input.value.trim() + "”." : "Type to search.");
    list.appendChild(empty);
  }
  select(palette.items.length ? 0 : -1, false);
}

function select(i, scroll = true) {
  palette.active = i;
  for (const b of $$(".palette-item", palette.list)) b.setAttribute("aria-selected", String(Number(b.dataset.i) === i));
  const cur = $(`#palette-opt-${i}`, palette.list);
  if (cur) {
    palette.input.setAttribute("aria-activedescendant", cur.id);
    if (scroll) cur.scrollIntoView({ block: "nearest" });
  } else {
    palette.input.removeAttribute("aria-activedescendant");
  }
}

function move(d) {
  const n = palette.items.length;
  if (!n) return;
  select((palette.active + d + n) % n);
}

function choose(item, e) {
  if (!item) return;
  closePalette(!item.href);
  if (item.run) { item.run(); return; }
  if (item.href) {
    if (e && (e.ctrlKey || e.metaKey)) window.open(item.href, "_blank", "noopener");
    else location.assign(item.href);
  }
}

function refresh() {
  const q = palette.input.value.trim();
  const local = staticItems().filter((it) => matches(it, q));
  const groups = new Map([["Go to", []], ["Reports", []], ["Signatures", []], ["Actions", []], ["Theme", []]]);
  for (const it of local) groups.get(it.group).push(it);
  render(groups);
  clearTimeout(palette.timer);
  if (q.length < 2) return;
  const seq = ++palette.seq;
  palette.timer = setTimeout(async () => {
    try {
      const res = await fetch("/api/search?q=" + encodeURIComponent(q), { headers: { Accept: "application/json" } });
      if (!res.ok || seq !== palette.seq) return;
      const data = await res.json();
      groups.set("Reports", (data.submissions || []).map((s) => ({
        title: s.title, icon: "device", href: s.href,
        // dated in the viewer's zone, as the list is
        sub: [s.uploaded_at ? "Uploaded " + formatLocal(s.uploaded_at) : "", s.detail].filter(Boolean).join(" · "),
        hint: s.severity || s.status || "",
        hintClass: s.severity ? "badge badge-sev-" + s.severity : s.status ? "badge badge-status-" + s.status : "",
      })));
      groups.set("Signatures", (data.signatures || []).map((s) => ({ title: s.title, sub: s.detail, icon: "bug", href: s.href })));
      const keep = palette.items[palette.active]?.title;
      render(groups);
      const again = palette.items.findIndex((it) => it.title === keep);
      if (again > 0) select(again, false);
    } catch { /* the static items stay */ }
  }, 140);
}

export function openPalette(prefill = "") {
  if (!palette.root) buildPalette();
  if (!palette.root.hidden) { palette.input.select(); return; }
  palette.lastFocus = document.activeElement;
  palette.root.hidden = false;
  palette.input.value = prefill;
  refresh();
  palette.input.focus();
}

function closePalette(restore = true) {
  if (!palette.root || palette.root.hidden) return;
  palette.root.hidden = true;
  clearTimeout(palette.timer);
  palette.seq++;
  if (restore && palette.lastFocus?.focus) palette.lastFocus.focus({ preventScroll: true });
}

document.addEventListener("keydown", (e) => {
  if ((e.ctrlKey || e.metaKey) && !e.altKey && !e.shiftKey && e.key.toLowerCase() === "k") {
    e.preventDefault();
    if (palette.root && !palette.root.hidden) closePalette();
    else openPalette();
  }
});
for (const b of $$("[data-palette-open]")) b.addEventListener("click", () => openPalette());

// the page's shortcuts listen from here on. shell.js is a module, run after
// the page is drawn and after its imports load, so a key pressed before this
// is lost; the browser tests wait for this mark before they press one (12.3).
document.documentElement.dataset.shell = "ready";
