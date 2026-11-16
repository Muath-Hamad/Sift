// viewer.js — the log viewer from docs/03-system-architecture.md §13 and
// docs/05-design-spec.md §8. Rows are built with createElement and
// textContent only; log text never goes through innerHTML.
//
// Server contract this module expects (task 4.2 implements it):
//
//   GET /api/submissions/{id}/lines?section=logger|logcat&offset=N&limit=200
//       &levels=VDIWE&tags=a,b&thread=T&version=V&fold=1
//     → { total, matched, offset, lines: [item…], tags?: [..], versions?: [..] }
//     item: { n, e, lvl:"V".."E"|"M", tag, thr, ver, ts, ts_ms, msg, stack, ev:[ids], raw?, frame? }
//       n   1-based file line          e     0-based entry index in the stream
//       thr "main" | "25" | "1204 1290" (logcat pid tid)
//       stack folded continuation count (fold=1);  frame=true marks a continuation row (fold=0)
//       raw the physical line as written (used for copy); reconstructed if absent
//     extra: &entry=E&fold=0 → only that entry's lines (expanding a fold)
//            &line=N          → the window starting at the entry containing line N, with
//                               `offset` set to that entry's index in the filtered set
//   GET /api/submissions/{id}/search?section=&q=&regex=0|1&case=0|1&limit=500
//       &levels=&tags=&thread=&version=   (the viewer's filters, for v)
//     → { matches: [{n, e, v}], total, visible, truncated }
//       v  whether the filters would show that line; total/visible count all matches
//   Lines, search and facets also take the hides (11.4, 12.2): hide=<keys>,
//   only=<key>, xtags=<tags>, xthreads=<threads>, xversions=<versions>; the
//   first page of lines names them in `hidden: [{kind, key, label, n}]`.
//   GET /api/submissions/{id}/related?job=JOB::…  |  ?recipient=42
//     → { jobs: [{job_id, factory_key, queue_key, run_attempt, max_attempts, lifespan,
//                 next_run, is_running, memory_only, constraints:[{factory_key, memory_only}]}],
//         lines: [item…] }

const ROW = 20;          // px, fixed by --t-log; never measure
const PAGE = 200;        // entries per fetch
const OVERSCAN = 50;     // rows rendered above and below the viewport
const LEVELS = ["V", "D", "I", "W", "E"];
const ID_TOKEN = /JOB::[0-9a-f-]+|RecipientId::\d+/g;

const el = (tag, cls, text) => {
  const e = document.createElement(tag);
  if (cls) e.className = cls;
  if (text !== undefined) e.textContent = text;
  return e;
};
const svgIcon = (name) => {
  const s = document.createElementNS("http://www.w3.org/2000/svg", "svg");
  s.setAttribute("class", "icon");
  const u = document.createElementNS("http://www.w3.org/2000/svg", "use");
  u.setAttribute("href", "#" + name);
  s.appendChild(u);
  return s;
};

export class Viewer {
  constructor(opts) {
    this.root = opts.root;
    this.wrap = opts.wrap;
    this.toolbar = opts.toolbar;
    this.id = opts.submission;
    this.threads = opts.threads;
    // gutter dots arrive with the lines (it.dot), a window at a time (8.19);
    // hiddenEvents holds the ones dismissed since those lines were fetched
    this.hiddenEvents = new Set();

    // filter state, mirrored in the URL
    this.state = {
      section: opts.section || "logger",
      levels: new Set(LEVELS),
      tags: new Set(),
      thread: "",
      version: "",
      q: "",
      regex: false,
      caseSensitive: false,
      wrap: false,
      events: true,
      // "Hide lines like this" (11.4): shapes by signature key, the one
      // shape shown alone, and whole tags; the filters panel's Hide on a
      // thread or a version (12.2)
      hide: new Set(),
      only: "",
      xtags: new Set(),
      xthreads: new Set(),
      xversions: new Set(),
    };
    // what each hide names and hides, for its chip: "sig:k" | "tag:t" |
    // "thread:t" | "version:v" | "only:k" → {label, n}; filled by the row
    // menu, the filters panel and the lines API
    this.hideInfo = new Map();
    // one tab per log of a report that joined several (13.2); none for one
    this.fileTabs = [...document.querySelectorAll("[data-file-tabs] [data-file]")].map((el) => ({
      el, n: el.dataset.file === "all" ? 0 : Number(el.dataset.file), from: Number(el.dataset.from) || 0, to: Number(el.dataset.to) || 0,
    }));
    this.readURL();

    // data
    this.pages = new Map();   // pageIndex → items[]
    this.inflight = new Map();
    this.matched = 0;
    this.total = 0;
    this.expanded = new Map(); // entry index → items[] (fold=0 lines)
    this.matches = [];         // [{n, e, v}] from the server; v = visible under the filters
    this.visible = [];         // indices into matches with v
    this.matchIdx = -1;        // index into matches of the current match
    this.matchPos = -1;        // position within visible
    this.searched = "";        // the query the server last answered
    this.searchGen = 0;
    this.lastSearch = null;
    this.cursor = -1;          // entry index with the cursor
    this.selected = new Set(); // entry indices
    this.anchor = -1;
    this.generation = 0;

    this.buildDOM();
    this.bindFacets();
    this.bindToolbar();
    this.bindKeys();
    this.bindFileTabs();
    this.revealFileTab();
    document.addEventListener("sift:help", () => this.toggleHelp());
    this.root.addEventListener("scroll", () => { this.schedule(); this.closeHideMenu(); });
    this.root.addEventListener("copy", (e) => this.onNativeCopy(e));
    new ResizeObserver(() => this.schedule()).observe(this.root);
    this.reload();
    this.applyURLToToolbar();
    // With a search pre-filled, runSearch positions on the line; without
    // one, jump straight there.
    if (this.startLine && [...this.state.q].length < 2) {
      const n = this.startLine;
      this.startLine = 0;
      this.jumpToLine(n, this.state.section, false);
    }
  }

  // ---------- DOM ----------
  buildDOM() {
    this.root.textContent = "";
    this.top = el("div", "spacer");
    this.body = el("div", "rows");
    this.bottom = el("div", "spacer");
    this.body.setAttribute("role", "rowgroup");
    this.top.setAttribute("aria-hidden", "true");
    this.bottom.setAttribute("aria-hidden", "true");
    this.root.append(this.top, this.body, this.bottom);
    this.root.setAttribute("aria-label", this.state.section === "logcat" ? "LOGCAT" : "LOGGER");
    this.root.classList.toggle("logcat", this.state.section === "logcat");
    this.root.classList.toggle("wrap", this.state.wrap);
    this.eventsPanel = this.wrap.querySelector(".events");
    // on a phone the side panels cover the log, so they start closed and
    // open over it on their toolbar button (task 11.1)
    this.narrow = window.matchMedia?.("(max-width: 768px)").matches ?? false;
    if (this.narrow) this.state.events = false;
    if (this.eventsPanel) this.eventsPanel.hidden = !this.state.events;
    this.facetsBox = this.wrap.querySelector("[data-facets]");
    let facets = !this.narrow && window.innerWidth >= 1100;
    try { const saved = localStorage.getItem("sift-facets"); if (saved !== null && !this.narrow) facets = saved === "1"; } catch {}
    this.setFacets(facets, false);
  }

  // ---------- facets (task 11.1) ----------
  // The panel beside the log: every level, tag, thread and version of the
  // stream with how many entries choosing it would show; a click filters.

  setFacets(on, remember) {
    this.facetsOn = on;
    if (this.facetsBox) this.facetsBox.hidden = !on;
    this.wrap.classList.toggle("show-facets", on && this.narrow);
    this.toolbar?.querySelector("[data-facets-toggle]")?.setAttribute("aria-pressed", String(on));
    if (remember && !this.narrow) { try { localStorage.setItem("sift-facets", on ? "1" : "0"); } catch {} }
    if (on && this.facetsStale) this.loadFacets();
    this.schedule?.();
  }

  filtersActive() {
    return this.state.levels.size < LEVELS.length || this.state.tags.size > 0 || !!this.state.thread || !!this.state.version ||
      this.state.hide.size > 0 || !!this.state.only || this.state.xtags.size > 0 ||
      this.state.xthreads.size > 0 || this.state.xversions.size > 0;
  }

  // syncFilterUI lights the pills a filter is set on and offers the way out
  syncFilterUI() {
    const t = this.toolbar;
    t.querySelector("#thread-select")?.closest(".select")?.classList.toggle("is-set", !!this.state.thread);
    t.querySelector("#version-select")?.closest(".select")?.classList.toggle("is-set", !!this.state.version);
    const clear = t.querySelector("[data-clear-filters]");
    if (clear) clear.hidden = !this.filtersActive();
  }

  async loadFacets() {
    if (!this.facetsBox || this.facetsBox.hidden) { this.facetsStale = true; return; }
    this.facetsStale = false;
    const gen = (this.facetsGen = (this.facetsGen || 0) + 1);
    // while new counts are on their way the panel is not drawn from the
    // old ones (takeHidden), so focus moves once, onto the new rows (12.2)
    this.facetsLoading = true;
    let data;
    try { data = await this.fetchJSON("facets", this.params({})); } catch { if (gen === this.facetsGen) this.facetsLoading = false; return; }
    if (gen !== this.facetsGen) return;
    this.facetsLoading = false;
    this.facetsData = data;
    this.renderFacets();
  }

  renderFacets() {
    const box = this.facetsBox, data = this.facetsData;
    if (!box || !data) return;
    const focused = document.activeElement && box.contains(document.activeElement) ? document.activeElement : null;
    const refocus = focused ? { keys: this.facetFocusKeys(focused), search: focused.classList.contains("facet-search"), caret: focused.selectionStart } : null;
    box.textContent = "";
    const fmt = (n) => n.toLocaleString("en-US");

    const head = el("div", "facets-head");
    head.appendChild(el("span", "ft", "Filters"));
    const clear = el("button", "btn btn-quiet btn-sm", "Clear");
    clear.type = "button";
    clear.dataset.clearFilters = "";
    clear.dataset.facetKey = "clear";
    clear.hidden = !this.filtersActive();
    head.appendChild(clear);
    const close = el("button", "btn btn-quiet btn-sm btn-icon");
    close.type = "button";
    close.dataset.facetsToggle = "";
    close.dataset.facetKey = "close";
    close.setAttribute("aria-label", "Hide the filters");
    close.appendChild(svgIcon("i-x"));
    head.appendChild(close);
    box.appendChild(head);

    const section = (title, extra) => {
      const sec = el("section", "facet");
      const h = el("h3", "", title);
      if (extra) h.appendChild(el("span", "", extra));
      sec.appendChild(h);
      const ul = el("ul");
      sec.appendChild(ul);
      box.appendChild(sec);
      return { sec, ul };
    };
    const item = (ul, key, pressed, label, n, max, opts = {}) => {
      const li = el("li");
      const b = el("button", "facet-item" + (n === 0 ? " zero" : ""));
      b.type = "button";
      b.dataset.facetKey = key;
      Object.assign(b.dataset, opts.data || {});
      b.setAttribute("aria-pressed", String(pressed));
      b.style.setProperty("--share", max > 0 ? String(Math.max(0.02, n / max).toFixed(3)) : "0");
      const boxEl = el("span", "box");
      boxEl.appendChild(svgIcon("i-check"));
      b.appendChild(boxEl);
      if (opts.swatch) b.appendChild(el("span", "swatch " + opts.swatch));
      const fl = el("span", "fl", label);
      if (opts.small) { fl.appendChild(document.createTextNode(" ")); fl.appendChild(el("small", "", opts.small)); }
      b.appendChild(fl);
      b.appendChild(el("span", "fn", fmt(n)));
      b.title = opts.title || label;
      li.appendChild(b);
      // Only and Hide (12.2): buttons beside the row's, never inside it
      if (opts.act) {
        li.classList.add("has-acts");
        const acts = el("span", "facet-acts");
        for (const [act, text, name] of [["only", "Only", "Show only " + opts.act.name], ["hide", "Hide", "Hide " + opts.act.name]]) {
          const a = el("button", "facet-act", text);
          a.type = "button";
          a.dataset.facetAct = act;
          a.dataset.facetKind = opts.act.kind;
          a.dataset.facetValue = opts.act.value;
          a.dataset.facetLabel = label;
          a.dataset.facetN = String(n);
          a.dataset.facetKey = act + "-" + key;
          a.setAttribute("aria-label", name);
          a.title = name;
          acts.appendChild(a);
        }
        li.appendChild(acts);
      }
      ul.appendChild(li);
    };

    // what the row menu hid (11.4), first, with the way back
    const hidden = this.hiddenList();
    if (hidden.length) {
      const hs = section("Hidden", data.hidden ? " · " + fmt(data.hidden) + " lines" : "");
      const kinds = { only: "Only: ", tag: "Tag: ", thread: "Thread: ", version: "Version: " };
      for (const h of hidden) {
        const li = el("li", "facet-hidden");
        const label = hideLabel(h);
        const fl = el("span", "fl", (kinds[h.kind] || "") + label);
        fl.title = label;
        li.appendChild(fl);
        if (h.n != null) li.appendChild(el("span", "fn", fmt(h.n)));
        const x = el("button", "btn btn-quiet btn-sm btn-icon");
        x.type = "button";
        x.dataset.unhide = h.kind + ":" + h.key;
        x.dataset.facetKey = "unhide-" + h.kind + "-" + h.key;
        x.setAttribute("aria-label", showAgain(h));
        x.appendChild(svgIcon("i-x"));
        li.appendChild(x);
        hs.ul.appendChild(li);
      }
    }

    const names = { V: "Verbose", D: "Debug", I: "Info", W: "Warning", E: "Error" };
    const lv = section("Level");
    const lmax = Math.max(...LEVELS.map((l) => data.levels[l] || 0), 1);
    for (const l of LEVELS) item(lv.ul, "level-" + l, this.state.levels.has(l), names[l], data.levels[l] || 0, lmax, { swatch: "lvl-" + l, data: { facetLevel: l }, title: names[l] + " — press " + (LEVELS.indexOf(l) + 1) + " to toggle", act: { kind: "level", value: l, name: names[l] } });

    const tags = data.tags || [];
    const tg = section("Tags", tags.length ? " · " + fmt(tags.length) : "");
    if (tags.length > 8) {
      const search = el("input", "input facet-search");
      search.type = "search";
      search.placeholder = "Find a tag";
      search.setAttribute("aria-label", "Find a tag");
      search.value = this.facetTagQuery || "";
      search.dataset.facetKey = "tag-search";
      tg.sec.insertBefore(search, tg.ul);
    }
    const q = (this.facetTagQuery || "").toLowerCase();
    let shown = tags.filter((t) => !q || t.tag.toLowerCase().includes(q) || (t.name || "").toLowerCase().includes(q));
    // what the reader picked stays in view, found or not
    for (const t of this.state.tags) if (!shown.some((x) => x.tag === t)) shown.unshift({ tag: t, n: tags.find((x) => x.tag === t)?.n || 0 });
    const limit = this.facetAllTags || q ? shown.length : 12;
    const tmax = Math.max(...tags.map((t) => t.n), 1);
    for (const t of shown.slice(0, limit)) item(tg.ul, "tag-" + t.tag, this.state.tags.has(t.tag), t.tag, t.n, tmax, { small: t.name ? "(" + t.name + ")" : "", data: { facetTag: t.tag }, title: t.name ? t.tag + " — " + t.name + ", as this log's stack frames name it" : t.tag, act: { kind: "tag", value: t.tag, name: "tag " + t.tag } });
    if (!shown.length) tg.sec.appendChild(el("div", "facet-empty", q ? "No tag matches." : "No tags in this stream."));
    if (shown.length > limit || (this.facetAllTags && shown.length > 12 && !q)) {
      const more = el("button", "btn btn-quiet btn-sm facet-more", this.facetAllTags ? "Show fewer" : "Show all " + fmt(shown.length) + " tags");
      more.type = "button";
      more.dataset.facetMore = "";
      more.dataset.facetKey = "more";
      tg.sec.appendChild(more);
    }

    // a dimension with something hidden keeps its section, so the last
    // value left can still be picked or hidden (12.2)
    const single = (title, list, current, key, hiding) => {
      if (!list.length || (list.length < 2 && !current && !hiding)) return;
      const sec = section(title);
      const max = Math.max(...list.map((v) => v.n), 1);
      for (const v of list) item(sec.ul, key + "-" + v.value, current === v.value, v.label, v.n, max, { data: key === "thread" ? { facetThread: v.value } : { facetVersion: v.value }, act: { kind: key, value: v.value, name: key + " " + v.label } });
    };
    single("Thread", data.threads || [], this.state.thread, "thread", this.state.xthreads.size > 0);
    single("Version", data.versions || [], this.state.version, "version", this.state.xversions.size > 0);

    if (refocus) {
      let again = null;
      if (refocus.search) again = box.querySelector(".facet-search");
      else for (const k of refocus.keys) if (k && (again = box.querySelector(`[data-facet-key="${CSS.escape(k)}"]`))) break;
      if (again) {
        again.focus({ preventScroll: true });
        if (refocus.search && refocus.caret != null) again.setSelectionRange?.(refocus.caret, refocus.caret);
      }
    }
  }

  // facetFocusKeys lists where focus goes when the panel is drawn again:
  // the same control first. An action that takes its row away — Hide on a
  // tag, thread or version, or × in the Hidden list — then hands it to
  // where the value went, and after that to the same control on the row
  // below or above (12.2).
  facetFocusKeys(focused) {
    const d = focused.dataset;
    const keys = [d.facetKey];
    if (d.facetAct === "hide" && d.facetKind !== "level") keys.push("unhide-" + d.facetKind + "-" + d.facetValue);
    if (d.unhide) { const at = d.unhide.indexOf(":"); keys.push(d.unhide.slice(0, at) + "-" + d.unhide.slice(at + 1)); }
    const li = focused.closest("li");
    for (const sib of [li?.nextElementSibling, li?.previousElementSibling]) {
      const c = sib && (d.facetAct ? sib.querySelector(`[data-facet-act="${d.facetAct}"]`) : sib.querySelector("button"));
      if (c?.dataset.facetKey) keys.push(c.dataset.facetKey);
    }
    return keys;
  }

  bindFacets() {
    const box = this.facetsBox;
    if (!box) return;
    box.addEventListener("click", (e) => {
      const b = e.target.closest("button");
      if (!b) return;
      if (b.dataset.unhide !== undefined) { this.unhide(b.dataset.unhide); return; }
      if (b.dataset.facetAct) { this.facetAction(b.dataset.facetAct, b.dataset.facetKind, b.dataset.facetValue, b.dataset.facetLabel, Number(b.dataset.facetN)); return; }
      if (b.dataset.facetLevel) { this.toggleLevel(b.dataset.facetLevel); return; }
      if (b.dataset.facetTag !== undefined) {
        const tag = b.dataset.facetTag;
        if (this.state.tags.has(tag)) this.removeTag(tag); else this.addTag(tag);
        return;
      }
      if (b.dataset.facetThread !== undefined) { this.setSelect("thread", this.state.thread === b.dataset.facetThread ? "" : b.dataset.facetThread); return; }
      if (b.dataset.facetVersion !== undefined) { this.setSelect("version", this.state.version === b.dataset.facetVersion ? "" : b.dataset.facetVersion); return; }
      if (b.dataset.facetMore !== undefined) { this.facetAllTags = !this.facetAllTags; this.renderFacets(); return; }
      if (b.dataset.clearFilters !== undefined) { this.clearFilters(); return; }
      if (b.dataset.facetsToggle !== undefined) { this.setFacets(false, true); this.toolbar.querySelector("[data-facets-toggle]")?.focus(); }
    });
    box.addEventListener("input", (e) => {
      if (!e.target.classList.contains("facet-search")) return;
      this.facetTagQuery = e.target.value;
      this.renderFacets();
    });
    box.addEventListener("keydown", (e) => {
      if (e.key === "Escape" && this.narrow) { this.setFacets(false, false); this.toolbar.querySelector("[data-facets-toggle]")?.focus(); }
    });
  }

  // facetAction is a row's Only or Hide (12.2). Only shows just this value
  // of its dimension; Hide shows everything but it.
  facetAction(act, kind, value, label, n) {
    if (kind === "level") {
      if (act === "only") this.onlyLevel(value);
      else if (this.state.levels.has(value)) this.toggleLevel(value);
      return;
    }
    if (kind === "tag") {
      if (act === "only") this.onlyTag(value); else this.hideTag(value, undefined, n);
      return;
    }
    if (act === "only") { if (this.state[kind] !== value) this.setSelect(kind, value); return; }
    this.hideValue(kind, value, label, n);
  }

  // onlyLevel turns every level off but l
  onlyLevel(l) {
    if (this.state.levels.size === 1 && this.state.levels.has(l)) return;
    this.state.levels = new Set([l]);
    for (const b of this.toolbar.querySelectorAll("[data-level]")) b.setAttribute("aria-pressed", String(b.dataset.level === l));
    this.reload(true);
  }

  // onlyTag picks tag alone, in place of every tag picked, and shows it
  // again if it was hidden
  onlyTag(tag) {
    if (this.state.tags.size === 1 && this.state.tags.has(tag) && !this.state.xtags.has(tag)) return;
    for (const t of [...this.state.tags]) {
      if (t === tag) continue;
      this.state.tags.delete(t);
      for (const c of this.toolbar.querySelectorAll("#tag-chips [data-remove-tag]")) if (c.dataset.removeTag === t) c.closest(".chip")?.remove();
    }
    if (this.state.xtags.delete(tag)) this.renderHideChips();
    if (!this.state.tags.has(tag)) { this.state.tags.add(tag); this.addTagChip(tag, true); }
    this.reload(true);
  }

  // hideValue hides one thread or version (12.2), as hideTag hides a tag:
  // a chip and a Hidden row with the way back, and an Undo. Hiding the
  // value picked drops the pick, which would otherwise show nothing.
  hideValue(kind, value, label, n) {
    (kind === "thread" ? this.state.xthreads : this.state.xversions).add(value);
    if (this.state[kind] === value) {
      this.state[kind] = "";
      const sel = this.toolbar.querySelector(kind === "thread" ? "#thread-select" : "#version-select");
      if (sel) sel.value = "";
    }
    this.hideInfo.set(kind + ":" + value, { label: label || value });
    this.renderHideChips();
    this.reload(true);
    const what = `of ${kind} ${label || value}`;
    this.flash(n >= 0 ? `Hid ${plural(n, "line", "lines")} ${what}.` : `Hid the lines ${what}.`, { label: "Undo", run: () => this.unhide(kind + ":" + value) });
  }

  // setSelect changes the thread or version filter as its select would;
  // picking a hidden value shows it again (12.2)
  setSelect(which, value) {
    if (value && (which === "thread" ? this.state.xthreads : this.state.xversions).delete(value)) this.renderHideChips();
    this.state[which] = value;
    const sel = this.toolbar.querySelector(which === "thread" ? "#thread-select" : "#version-select");
    if (sel) {
      if (value && ![...sel.options].some((o) => o.value === value)) { const o = el("option", "", value); o.value = value; sel.appendChild(o); }
      sel.value = value;
    }
    this.reload(true);
  }

  // ---------- hide lines like this (task 11.4) ----------

  // openHideMenu asks the server what the row's shape and tag cover and
  // offers to hide either, or to show the shape alone.
  async openHideMenu(pos, anchor) {
    this.closeHideMenu(false);
    const it = this.item(pos);
    if (!it || it.lvl === "M") return;
    const menu = el("div", "menu-pop row-menu");
    menu.setAttribute("role", "menu");
    menu.setAttribute("aria-label", "Lines like this");
    const status = el("div", "rm-status", "Counting the lines like this…");
    status.setAttribute("role", "status");
    menu.appendChild(status);
    document.body.appendChild(menu);
    const opener = document.activeElement;
    this.hideMenu = { menu, anchor };
    this.placeHideMenu();
    const outside = (e) => { if (!menu.contains(e.target)) this.closeHideMenu(false); };
    setTimeout(() => document.addEventListener("pointerdown", outside, { once: true }), 0);
    this.hideMenu.outside = outside;
    let like;
    try {
      const lp = new URLSearchParams({ e: String(it.e) });
      if (this.state.file) lp.set("file", String(this.state.file)); // that log's counts (13.2)
      like = await this.fetchJSON("like", lp);
    } catch (err) {
      status.textContent = err.message || "Could not count the lines.";
      return;
    }
    if (this.hideMenu?.menu !== menu) return;
    menu.textContent = "";
    const head = el("div", "rm-head", like.label || it.msg || "");
    head.title = like.label || "";
    menu.appendChild(head);
    const items = [];
    const item = (label, sub, run) => {
      const b = el("button", "menu-item rm-item");
      b.type = "button";
      b.setAttribute("role", "menuitem");
      b.appendChild(el("span", "rm-l", label));
      if (sub) b.appendChild(el("span", "rm-s", sub));
      b.addEventListener("click", () => { this.closeHideMenu(false); run(); this.root.focus({ preventScroll: true }); });
      menu.appendChild(b);
      items.push(b);
    };
    item(`Hide ${plural(like.n, "line", "lines")} like this`, "the same message, whatever its ids and numbers", () => this.hideLike(like));
    if (like.tag) item(`Hide ${plural(like.tagN, "line", "lines")} tagged ${like.tag}`, "everything under this tag", () => this.hideTag(like.tag, like.tagN));
    item(`Show only the ${plural(like.n, "line", "lines")} like this`, "and hide everything else", () => this.showOnly(like));
    if (like.sigId) {
      // the same shape in every report: its signature's page (11.12)
      menu.appendChild(el("div", "rm-sep"));
      const a = el("a", "menu-item rm-item rm-across");
      a.href = `/signatures/${like.sigId}`;
      a.setAttribute("role", "menuitem");
      a.appendChild(el("span", "rm-l", "See it across all reports"));
      a.appendChild(el("span", "rm-s", like.reports > 1 ? `in ${plural(like.reports, "report", "reports")} · ${plural(like.lines, "line", "lines")}` : "only this report has it so far"));
      menu.appendChild(a);
      items.push(a);
    }
    this.placeHideMenu();
    items[0].focus();
    menu.addEventListener("keydown", (e) => {
      const i = items.indexOf(document.activeElement);
      if (e.key === "ArrowDown") { e.preventDefault(); items[(i + 1) % items.length].focus(); }
      else if (e.key === "ArrowUp") { e.preventDefault(); items[(i - 1 + items.length) % items.length].focus(); }
      else if (e.key === "Escape" || e.key === "Tab") { e.preventDefault(); this.closeHideMenu(false); (opener?.isConnected ? opener : this.root).focus({ preventScroll: true }); }
    });
  }

  placeHideMenu() {
    const m = this.hideMenu;
    if (!m) return;
    const a = (m.anchor?.isConnected ? m.anchor : this.root).getBoundingClientRect();
    const w = m.menu.offsetWidth, h = m.menu.offsetHeight;
    const top = a.bottom + 4 + h > window.innerHeight - 8 ? Math.max(8, a.top - 4 - h) : a.bottom + 4;
    const left = Math.min(Math.max(8, a.right - w), window.innerWidth - w - 8);
    m.menu.style.top = top + "px";
    m.menu.style.left = left + "px";
  }

  closeHideMenu() {
    const m = this.hideMenu;
    if (!m) return;
    this.hideMenu = null;
    if (m.outside) document.removeEventListener("pointerdown", m.outside);
    m.menu.remove();
  }

  hideLike(like) {
    if (this.state.only === like.sig) this.state.only = "";
    this.state.hide.add(like.sig);
    this.hideInfo.set("sig:" + like.sig, { label: like.label, n: like.n });
    this.renderHideChips();
    this.reload(true);
    this.flash(`Hid ${plural(like.n, "line", "lines")} like this one.`, { label: "Undo", run: () => this.unhide("sig:" + like.sig) });
  }

  // hideTag hides tag; n is how many lines it covers in the stream, for the
  // chip, and said how many the notice names — the filters panel (12.2)
  // knows only the count beside its row, so the chip waits for the server's
  hideTag(tag, n, said = n) {
    this.state.xtags.add(tag);
    if (this.state.tags.has(tag)) {
      // a tag both picked and hidden would show nothing
      this.state.tags.delete(tag);
      for (const c of this.toolbar.querySelectorAll("#tag-chips [data-remove-tag]")) if (c.dataset.removeTag === tag) c.closest(".chip")?.remove();
    }
    this.hideInfo.set("tag:" + tag, { label: tag, n });
    this.renderHideChips();
    this.reload(true);
    this.flash(said >= 0 ? `Hid ${plural(said, "line", "lines")} tagged ${tag}.` : `Hid the lines tagged ${tag}.`, { label: "Undo", run: () => this.unhide("tag:" + tag) });
  }

  showOnly(like) {
    this.state.only = like.sig;
    this.state.hide.delete(like.sig);
    this.hideInfo.set("only:" + like.sig, { label: like.label, n: like.n });
    this.renderHideChips();
    this.reload(true);
  }

  // unhide takes one hide away: "sig:<key>", "tag:<tag>", "thread:<t>",
  // "version:<v>" or "only:<key>"
  unhide(spec) {
    const at = spec.indexOf(":");
    const kind = spec.slice(0, at), key = spec.slice(at + 1);
    if (kind === "sig") this.state.hide.delete(key);
    else if (kind === "tag") this.state.xtags.delete(key);
    else if (kind === "thread") this.state.xthreads.delete(key);
    else if (kind === "version") this.state.xversions.delete(key);
    else if (kind === "only" && this.state.only === key) this.state.only = "";
    this.renderHideChips();
    this.reload(true);
  }

  takeHidden(list) {
    for (const h of list) this.hideInfo.set(h.kind + ":" + h.key, { label: h.label, n: h.n });
    this.renderHideChips();
    if (this.facetsData && !this.facetsLoading) this.renderFacets();
  }

  hiddenList() {
    const out = [];
    const add = (kind, key) => out.push({ kind, key, ...(this.hideInfo.get(kind + ":" + key) || {}) });
    if (this.state.only) add("only", this.state.only);
    for (const k of this.state.hide) add("sig", k);
    for (const t of this.state.xtags) add("tag", t);
    for (const t of this.state.xthreads) add("thread", t);
    for (const v of this.state.xversions) add("version", v);
    return out;
  }

  // renderHideChips draws what is hidden beside the filters: "Hidden",
  // "Hidden tag", "Hidden thread", "Hidden version" or "Only", a sample of
  // the lines, how many, and ×.
  renderHideChips() {
    const box = this.toolbar.querySelector("#hide-chips");
    if (!box) return;
    box.textContent = "";
    const prefix = { sig: "Hidden", tag: "Hidden tag", thread: "Hidden thread", version: "Hidden version", only: "Only" };
    for (const h of this.hiddenList()) {
      const label = hideLabel(h);
      const chip = el("span", "chip chip-hide chip-" + h.kind);
      chip.appendChild(el("span", "ch-k", prefix[h.kind]));
      const v = el("span", "ch-v", label);
      v.title = label;
      chip.appendChild(v);
      if (h.n != null) chip.appendChild(el("span", "ch-n", fmt(h.n)));
      const x = el("button");
      x.type = "button";
      x.dataset.unhide = h.kind + ":" + h.key;
      x.setAttribute("aria-label", showAgain(h));
      x.appendChild(svgIcon("i-x"));
      chip.appendChild(x);
      box.appendChild(chip);
    }
    box.hidden = !box.childElementCount;
  }

  removeTag(tag) {
    this.state.tags.delete(tag);
    for (const c of this.toolbar.querySelectorAll("#tag-chips [data-remove-tag]")) if (c.dataset.removeTag === tag) c.closest(".chip")?.remove();
    this.reload(true);
  }

  notice(text) {
    this.body.textContent = "";
    this.top.style.height = "0px";
    this.bottom.style.height = "0px";
    this.body.appendChild(el("div", "viewer-notice", text));
  }

  // a filter set that leaves no entry says so, the way search says "No
  // matches", with the way out beside it (task 9.10, N16)
  emptyFilters() {
    this.notice("No entries match these filters. ");
    this.root.setAttribute("aria-rowcount", "0");
    const clear = el("button", "btn btn-quiet btn-sm", "Clear filters"); clear.type = "button";
    clear.addEventListener("click", () => this.clearFilters());
    this.body.firstChild.dataset.emptyFilters = "1";
    this.body.firstChild.appendChild(clear);
  }

  // ---------- URL state ----------
  readURL() {
    const p = new URLSearchParams(location.search);
    if (p.get("tab") === "logcat") this.state.section = "logcat";
    if (p.has("levels")) this.state.levels = new Set(p.get("levels").split("").filter((l) => LEVELS.includes(l)));
    if (!this.state.levels.size) this.state.levels = new Set(LEVELS); // none on is not a state (n9)
    if (p.get("tags")) this.state.tags = new Set(p.get("tags").split(",").filter(Boolean));
    const key = (k) => /^[0-9a-f]{16}$/.test(k);
    this.state.hide = new Set((p.get("hide") || "").split(",").filter(key));
    this.state.only = key(p.get("only") || "") ? p.get("only") : "";
    this.state.xtags = new Set((p.get("xtags") || "").split(",").filter(Boolean));
    this.state.xthreads = new Set((p.get("xthreads") || "").split(",").filter(Boolean));
    this.state.xversions = new Set((p.get("xversions") || "").split(",").filter(Boolean));
    this.state.thread = p.get("thread") || "";
    this.state.version = p.get("version") || "";
    // the log the page opened on: the server read ?file= and ?line= (13.2)
    this.state.file = this.fileTabs.find((t) => t.el.getAttribute("aria-selected") === "true")?.n || 0;
    this.state.q = p.get("q") || "";
    this.state.regex = p.get("regex") === "1";
    this.state.caseSensitive = p.get("case") === "1";
    this.state.wrap = p.get("wrap") === "1";
    this.state.events = p.get("events") !== "0";
    // with a mapping (13.1) the lines read with the source's names unless
    // the address asks for them as the log wrote them
    this.state.raw = p.get("names") === "raw";
    // ?line=N opens the viewer on one line — "Open at line N" from the
    // signature page (6.2). It is consumed once, not filter state, so it
    // stays off this.state and out of writeURL.
    this.startLine = Number(p.get("line")) || 0;
  }

  writeURL() {
    const url = new URL(location.href);
    const p = url.searchParams;
    const set = (k, v, def) => (v === def ? p.delete(k) : p.set(k, v));
    set("levels", LEVELS.filter((l) => this.state.levels.has(l)).join(""), "VDIWE");
    set("tags", [...this.state.tags].join(","), "");
    set("hide", [...this.state.hide].join(","), "");
    set("only", this.state.only, "");
    set("xtags", [...this.state.xtags].join(","), "");
    set("xthreads", [...this.state.xthreads].join(","), "");
    set("xversions", [...this.state.xversions].join(","), "");
    set("thread", this.state.thread, "");
    set("version", this.state.version, "");
    if (this.fileTabs.length) p.set("file", this.state.file ? String(this.state.file) : "all");
    set("q", this.state.q, "");
    set("regex", this.state.regex ? "1" : "0", "0");
    set("case", this.state.caseSensitive ? "1" : "0", "0");
    set("wrap", this.state.wrap ? "1" : "0", "0");
    set("names", this.state.raw ? "raw" : "", "");
    // a phone closes the panel for room, not as a choice to share
    if (!this.narrow) set("events", this.state.events ? "1" : "0", "1");
    history.replaceState(null, "", url);
  }

  applyURLToToolbar() {
    const t = this.toolbar;
    for (const b of t.querySelectorAll("[data-level]")) b.setAttribute("aria-pressed", String(this.state.levels.has(b.dataset.level)));
    for (const tag of this.state.tags) this.addTagChip(tag, false);
    this.renderHideChips();
    const th = t.querySelector("#thread-select"); if (th) th.value = this.state.thread;
    const ve = t.querySelector("#version-select"); if (ve) ve.value = this.state.version;
    const q = t.querySelector("#search-input"); if (q) q.value = this.state.q;
    t.querySelector("[data-search-regex]")?.setAttribute("aria-pressed", String(this.state.regex));
    t.querySelector("[data-search-case]")?.setAttribute("aria-pressed", String(this.state.caseSensitive));
    t.querySelector("[data-wrap]")?.setAttribute("aria-pressed", String(this.state.wrap));
    t.querySelector("[data-names-toggle]")?.setAttribute("aria-pressed", String(!this.state.raw));
    t.querySelector("[data-events-toggle]")?.setAttribute("aria-pressed", String(this.state.events));
    const clear = t.querySelector("[data-search-clear]"); if (clear) clear.hidden = !this.state.q;
    if (this.state.q) this.runSearch();
  }

  // ---------- toolbar ----------
  bindToolbar() {
    const t = this.toolbar;
    t.addEventListener("click", (e) => {
      const lvl = e.target.closest("[data-level]");
      if (lvl) { this.toggleLevel(lvl.dataset.level); return; }
      if (e.target.closest("[data-add-tag]")) { this.promptTag(); return; }
      const rm = e.target.closest("[data-remove-tag]");
      if (rm) { this.removeTag(rm.dataset.removeTag); return; }
      const uh = e.target.closest("[data-unhide]");
      if (uh) { this.unhide(uh.dataset.unhide); return; }
      if (e.target.closest("[data-wrap]")) { this.setWrap(!this.state.wrap); return; }
      if (e.target.closest("[data-names-toggle]")) { this.setNames(this.state.raw); return; }
      if (e.target.closest("[data-events-toggle]")) { this.setEvents(!this.state.events); return; }
      if (e.target.closest("[data-facets-toggle]")) { this.setFacets(!this.facetsOn, true); return; }
      if (e.target.closest("[data-clear-filters]")) { this.clearFilters(); return; }
      if (e.target.closest("[data-search-regex]")) { this.state.regex = !this.state.regex; e.target.closest("button").setAttribute("aria-pressed", String(this.state.regex)); this.render(); this.runSearch(); return; }
      if (e.target.closest("[data-search-case]")) { this.state.caseSensitive = !this.state.caseSensitive; e.target.closest("button").setAttribute("aria-pressed", String(this.state.caseSensitive)); this.render(); this.runSearch(); return; }
      if (e.target.closest("[data-search-clear]")) { this.setQuery(""); return; }
      if (e.target.closest("[data-match-prev]")) { this.stepMatch(-1, false); return; }
      if (e.target.closest("[data-match-next]")) { this.stepMatch(1, false); return; }
    });
    t.querySelector("#thread-select")?.addEventListener("change", (e) => this.setSelect("thread", e.target.value));
    t.querySelector("#version-select")?.addEventListener("change", (e) => this.setSelect("version", e.target.value));
    const q = t.querySelector("#search-input");
    if (q) {
      let timer = 0;
      q.addEventListener("input", () => {
        // highlight what is on screen right away; count and jump through
        // the server once typing pauses
        this.state.q = q.value;
        this.render();
        clearTimeout(timer);
        timer = setTimeout(() => this.setQuery(q.value), 180);
      });
      q.addEventListener("keydown", (e) => {
        if (e.key === "Enter") {
          e.preventDefault();
          clearTimeout(timer);
          if (q.value !== this.searched) this.setQuery(q.value); else this.stepMatch(e.shiftKey ? -1 : 1);
        }
        if (e.key === "Escape") { clearTimeout(timer); this.setQuery(""); this.root.focus(); }
      });
    }
  }

  // toggleLevel turns one level on or off. The last level on stays on:
  // with none, the lines API would read an empty levels= as "no filter"
  // and show everything while every chip says off (8.18 n9).
  toggleLevel(l) {
    if (this.state.levels.has(l) && this.state.levels.size === 1) {
      this.flash("At least one level stays on.");
      return;
    }
    if (this.state.levels.has(l)) this.state.levels.delete(l); else this.state.levels.add(l);
    this.toolbar.querySelector(`[data-level="${l}"]`)?.setAttribute("aria-pressed", String(this.state.levels.has(l)));
    this.reload(true);
  }

  promptTag() {
    const chips = this.toolbar.querySelector("#tag-chips");
    if (chips.querySelector("input")) return;
    const input = el("input", "input chip-input");
    input.placeholder = "tag";
    input.setAttribute("aria-label", "Tag to filter by");
    chips.insertBefore(input, chips.querySelector("[data-add-tag]"));
    input.focus();
    // Enter removes the input, and removing a focused input fires blur,
    // which would run done a second time mid-removal and throw (8.18 c10).
    let finished = false;
    const add = chips.querySelector("[data-add-tag]");
    const done = (commit) => {
      if (finished) return;
      finished = true;
      const v = input.value.trim();
      const hadFocus = document.activeElement === input;
      input.remove();
      if (commit && v) this.addTag(v);
      // focus goes back to "Add tag", not to <body> (n10)
      if (hadFocus) add?.focus();
    };
    // Enter commits on its keyup: committing on keydown moves focus to "Add
    // tag" while the key is still down, and the rest of that keystroke
    // would press it and open a new input. A keyup whose keydown landed
    // elsewhere (the Enter that pressed "Add tag") is ignored.
    let enterDown = false;
    input.addEventListener("keydown", (e) => {
      if (e.key === "Enter") { e.preventDefault(); enterDown = true; }
      if (e.key === "Escape") { e.preventDefault(); e.stopPropagation(); done(false); }
    });
    input.addEventListener("keyup", (e) => { if (e.key === "Enter" && enterDown) done(true); });
    input.addEventListener("blur", () => done(true));
  }

  addTag(tag) {
    if (this.state.tags.has(tag)) return;
    this.state.tags.add(tag);
    this.addTagChip(tag, true);
    this.reload(true);
  }

  addTagChip(tag, _fresh) {
    const chips = this.toolbar.querySelector("#tag-chips");
    const chip = el("span", "chip");
    chip.appendChild(el("span", "", tag));
    const x = el("button", "", "");
    x.type = "button";
    x.setAttribute("aria-label", "Remove " + tag);
    x.dataset.removeTag = tag;
    x.appendChild(svgIcon("i-x"));
    chip.appendChild(x);
    chips.insertBefore(chip, chips.querySelector("[data-add-tag]"));
  }

  setWrap(on) {
    this.state.wrap = on;
    this.root.classList.toggle("wrap", on);
    this.toolbar.querySelector("[data-wrap]")?.setAttribute("aria-pressed", String(on));
    this.writeURL();
  }

  // setNames shows the lines with the names in the build's mapping, or as
  // the log wrote them (13.1), keeping the reader's place.
  setNames(mapped) {
    if (!this.toolbar.querySelector("[data-names-toggle]")) return;
    this.state.raw = !mapped;
    this.toolbar.querySelector("[data-names-toggle]")?.setAttribute("aria-pressed", String(mapped));
    this.writeURL();
    this.reload(true);
    if (this.state.q) this.runSearch();
  }

  setEvents(on) {
    this.state.events = on;
    if (this.eventsPanel) this.eventsPanel.hidden = !on;
    this.wrap.classList.toggle("show-events", on && this.narrow);
    this.toolbar.querySelector("[data-events-toggle]")?.setAttribute("aria-pressed", String(on));
    this.writeURL();
    this.schedule();
  }

  // setFile shows one log of a report that joined several, or 0 for all
  // of them (13.2): a new stream, as switching to Logcat is.
  setFile(n) {
    if (n === this.state.file) return;
    this.state.file = n;
    for (const t of this.fileTabs) {
      const on = t.n === n;
      t.el.setAttribute("aria-selected", String(on));
      t.el.tabIndex = on ? 0 : -1;
    }
    this.revealFileTab();
    this.reload();
    if (this.state.q) this.runSearch();
    this.loadEventsPanel();
  }

  // loadEventsPanel draws the docked list again for the open log, as the
  // server drew it with the page (13.2). A tab opened while an older
  // answer is on its way wins.
  async loadEventsPanel() {
    if (!this.eventsPanel) return;
    const gen = (this.panelGen = (this.panelGen || 0) + 1);
    const p = new URLSearchParams();
    if (this.state.file) p.set("file", String(this.state.file));
    try {
      const res = await fetch(`/submissions/${encodeURIComponent(this.id)}/events/panel?${p}`, { headers: { Accept: "text/html" } });
      if (res.status === 401) { location.href = "/login"; return; }
      if (!res.ok) throw new Error();
      const t = document.createElement("template");
      t.innerHTML = await res.text();
      const next = t.content.querySelector(".events");
      if (!next || gen !== this.panelGen) return;
      next.hidden = this.eventsPanel.hidden;
      this.eventsPanel.replaceWith(next);
      this.eventsPanel = next;
      window.htmx?.process(next);
    } catch {
      if (gen === this.panelGen) this.notice("Could not load this log's events.");
    }
  }

  // revealFileTab scrolls the row of tabs, never the page, to centre the
  // open one: on a phone the row is wider than the screen.
  revealFileTab() {
    const t = this.fileTabs.find((x) => x.n === this.state.file);
    const row = t?.el.parentElement;
    if (!row || row.scrollWidth <= row.clientWidth) return;
    row.scrollLeft = t.el.offsetLeft - (row.clientWidth - t.el.offsetWidth) / 2;
  }

  // fileOf is the tab holding file line n; undefined without tabs.
  fileOf(n) {
    return this.fileTabs.find((t) => t.n && n >= t.from && n <= t.to);
  }

  bindFileTabs() {
    const list = document.querySelector("[data-file-tabs]");
    if (!list) return;
    list.addEventListener("click", (e) => {
      const b = e.target.closest("[data-file]");
      if (b) this.setFile(b.dataset.file === "all" ? 0 : Number(b.dataset.file));
    });
    // a tablist's keys: the arrows, Home and End move along the tabs
    list.addEventListener("keydown", (e) => {
      const i = this.fileTabs.findIndex((t) => t.el === document.activeElement);
      const last = this.fileTabs.length - 1;
      const j = { ArrowRight: i === last ? 0 : i + 1, ArrowLeft: i === 0 ? last : i - 1, Home: 0, End: last }[e.key];
      if (i < 0 || j === undefined) return;
      e.preventDefault();
      this.fileTabs[j].el.focus();
      this.setFile(this.fileTabs[j].n);
    });
  }

  setSection(section) {
    if (section === this.state.section) return;
    this.state.section = section;
    this.root.setAttribute("aria-label", section === "logcat" ? "LOGCAT" : "LOGGER");
    this.root.classList.toggle("logcat", section === "logcat");
    this.reload();
    if (this.state.q) this.runSearch();
  }

  // ---------- data ----------
  params(extra) {
    const p = new URLSearchParams();
    p.set("section", this.state.section);
    p.set("levels", LEVELS.filter((l) => this.state.levels.has(l)).join(""));
    if (this.state.tags.size) p.set("tags", [...this.state.tags].join(","));
    if (this.state.hide.size) p.set("hide", [...this.state.hide].join(","));
    if (this.state.only) p.set("only", this.state.only);
    if (this.state.xtags.size) p.set("xtags", [...this.state.xtags].join(","));
    if (this.state.xthreads.size) p.set("xthreads", [...this.state.xthreads].join(","));
    if (this.state.xversions.size) p.set("xversions", [...this.state.xversions].join(","));
    if (this.state.thread) p.set("thread", this.state.thread);
    if (this.state.version) p.set("version", this.state.version);
    if (this.state.raw) p.set("names", "raw");
    if (this.state.file) p.set("file", String(this.state.file));
    for (const k in extra) p.set(k, extra[k]);
    return p;
  }

  async fetchJSON(path, params) {
    const res = await fetch(`/api/submissions/${encodeURIComponent(this.id)}/${path}?${params}`, { headers: { Accept: "application/json" } });
    if (res.status === 401) { location.href = "/login"; throw new Error("signed out"); }
    if (!res.ok) {
      let msg = await res.text();
      try { msg = JSON.parse(msg).error || msg; } catch {}
      throw Object.assign(new Error(msg), { status: res.status });
    }
    return res.json();
  }

  // reload refetches the stream under the current filters. With anchor
  // (a filter change) it keeps the reader's place: the entry at the top
  // of the view stays at the top, or, if the new filters hide it, the
  // nearest visible entry after it (8.17); the cursor survives when its
  // entry is still visible nearby. Without anchor (a new stream) it
  // starts at the first line.
  reload(anchor = false) {
    const topLine = anchor && this.root.scrollTop > 0 ? this.topLine() : 0;
    const cursorLine = anchor && this.cursor >= 0 ? Number(this.item(this.cursor)?.n ?? 0) : 0;
    this.generation++;
    this.pages.clear();
    this.inflight.clear();
    this.expanded.clear();
    this.matched = 0;
    this.cursor = -1;
    this.selected.clear();
    this.writeURL();
    this.syncFilterUI();
    this.loadFacets();
    if (topLine) { this.anchorOn(topLine, cursorLine); return; }
    this.root.scrollTop = 0;
    this.loadPage(0).then(() => this.render()).catch((err) => this.showError(err));
  }

  // topLine is the file line of the first entry row in view, or 0.
  topLine() {
    const edge = this.root.getBoundingClientRect().top + 1;
    const top = [...this.body.querySelectorAll(".row[data-e]")].find((r) => r.getBoundingClientRect().bottom > edge);
    if (top) return Number(top.dataset.n) || 0;
    const it = this.item(Math.floor(this.root.scrollTop / ROW));
    return it ? Number(it.n) : 0;
  }

  // anchorOn asks the server where line n falls in the filtered stream —
  // the entry holding it, or the first visible one after it when the
  // filters hide it — and puts that entry at the top of the view.
  async anchorOn(n, cursorLine) {
    const gen = this.generation;
    let data;
    try {
      data = await this.fetchJSON("lines", this.params({ line: n, limit: PAGE, fold: 1 }));
    } catch (err) {
      if (gen !== this.generation) return;
      if (err.status === 404) { this.root.scrollTop = 0; this.loadPage(0).then(() => this.render()).catch((e) => this.showError(e)); return; }
      this.showError(err);
      return;
    }
    if (gen !== this.generation) return;
    const off = data.offset ?? 0;
    const lines = data.lines || [];
    if (off % PAGE === 0) this.pages.set(off / PAGE, lines);
    if (data.hidden) this.takeHidden(data.hidden);
    this.matched = data.matched ?? 0;
    this.total = data.total ?? this.total;
    this.showCount();
    const k = cursorLine ? lines.findIndex((l) => !l.frame && l.n === cursorLine) : -1;
    if (k >= 0) { this.cursor = off + k; this.selected.add(this.cursor); this.anchor = this.cursor; }
    // size the spacers first, then scroll: the area must be tall enough
    this.render();
    this.root.scrollTop = Math.min(off, Math.max(0, this.matched - 1)) * ROW;
    this.render();
  }

  showCount() {
    this.setCount(this.matched === this.total ? `${fmt(this.total)} entries` : `${fmt(this.matched)} of ${fmt(this.total)} entries`);
  }

  showError(err) {
    if (err.status === 404 || err.status === 501) {
      this.notice("Log lines are not available for this submission yet; the viewer lights up once the parser and the lines API land.");
    } else if (err.message !== "signed out") {
      this.notice(err.message || "Could not load the log.");
    }
    this.setCount("");
  }

  loadPage(pi) {
    if (this.pages.has(pi)) return Promise.resolve(this.pages.get(pi));
    if (this.inflight.has(pi)) return this.inflight.get(pi);
    const gen = this.generation;
    const p = this.fetchJSON("lines", this.params({ offset: pi * PAGE, limit: PAGE, fold: 1 })).then((data) => {
      if (gen !== this.generation) return [];
      this.inflight.delete(pi);
      this.pages.set(pi, data.lines || []);
      this.matched = data.matched ?? 0;
      this.total = data.total ?? 0;
      if (data.hidden) this.takeHidden(data.hidden);
      if (data.versions) this.fillSelect("#version-select", data.versions, this.state.version);
      this.showCount();
      return this.pages.get(pi);
    });
    this.inflight.set(pi, p);
    return p;
  }

  fillSelect(sel, values, current) {
    const s = this.toolbar.querySelector(sel);
    if (!s || s.dataset.filled) return;
    s.dataset.filled = "1";
    for (const v of values) {
      if ([...s.options].some((o) => o.value === v)) continue;
      const o = el("option", "", v); o.value = v; s.appendChild(o);
    }
    s.value = current;
  }

  setCount(text) {
    const c = this.toolbar.querySelector("#entry-count");
    if (c) c.textContent = text;
  }

  item(i) {
    const page = this.pages.get(Math.floor(i / PAGE));
    return page ? page[i % PAGE] : undefined;
  }

  // ---------- virtualized render ----------
  schedule() {
    if (this.raf) return;
    this.raf = requestAnimationFrame(() => { this.raf = 0; this.render(); });
  }

  // Row layout: each matched entry occupies ROW px, plus ROW px per
  // expanded frame. Expansions are rare, so a linear pass over the
  // expanded map is fine.
  extraBefore(i) {
    let extra = 0;
    for (const [e, lines] of this.expanded) if (e < i) extra += lines.length;
    return extra;
  }

  // locate maps a virtual row — entries plus the frames of expanded
  // entries, in order — to its entry index and, for a frame, its 1-based
  // position under that entry (9.2: an expanded entry's frames go through
  // the same window as every other row, so a 4 095-frame stack never puts
  // thousands of rows in the page).
  locate(R) {
    let i = R;
    for (const [e, lines] of [...this.expanded].sort((a, b) => a[0] - b[0])) {
      const vstart = e + this.extraBefore(e);
      if (R <= vstart) break;
      if (R <= vstart + lines.length) return { i: e, off: R - vstart };
      i -= lines.length;
    }
    return { i, off: 0 };
  }

  render() {
    // with no page yet but a known total (a jump that ran ahead of the
    // first page) the spacers are still sized and the pages requested
    if (!this.pages.size && !this.matched) return;
    if (!this.matched && this.total > 0) {
      // the notice stays put across renders: rebuilt on every scroll or
      // resize tick, its button would be replaced between mousedown and
      // mouseup and the click would land on nothing
      if (!this.body.querySelector("[data-empty-filters]")) this.emptyFilters();
      return;
    }
    const viewH = this.root.clientHeight;
    const scrollTop = this.root.scrollTop;
    const totalRows = this.matched + [...this.expanded.values()].reduce((a, l) => a + l.length, 0);
    // the window is a run of virtual rows; each maps to an entry or to
    // one frame of an expanded entry
    const R0 = Math.max(0, Math.floor(scrollTop / ROW) - OVERSCAN);
    const count = Math.ceil(viewH / ROW) + OVERSCAN * 2;
    const R1 = Math.min(totalRows, R0 + count);
    const first = this.locate(R0).i;
    const last = Math.min(this.matched, (R1 > R0 ? this.locate(R1 - 1).i : first) + 1);

    const needed = new Set();
    for (let i = first; i < last; i += PAGE) needed.add(Math.floor(i / PAGE));
    if (last > first) needed.add(Math.floor((last - 1) / PAGE));
    const missing = [...needed].filter((pi) => !this.pages.has(pi));
    if (missing.length) {
      Promise.all(missing.map((pi) => this.loadPage(pi))).then(() => this.schedule()).catch((err) => this.showError(err));
    }

    // Rebuilding the rows drops the focused id token with them; a Tab that
    // reached it would then start over from the top of the grid (a real
    // keyboard trap on a long log). Remember it by line and value and put
    // focus back on its replacement, or on the grid if it scrolled away.
    const active = document.activeElement;
    const keep = active && active.dataset && active.dataset.idToken !== undefined && this.body.contains(active)
      ? { n: active.closest(".row")?.dataset.n, token: active.dataset.idToken } : null;
    this.body.textContent = "";
    let rendered = 0;
    // aria-rowindex: the virtualized rows say where they sit in the whole
    // stream (8.18 n11), counting expanded frames as rows
    let rowIndex = R0 + 1;
    const add = (r) => { r.setAttribute("aria-rowindex", String(rowIndex++)); this.body.appendChild(r); rendered++; };
    for (let R = R0; R < R1; R++) {
      const { i, off } = this.locate(R);
      if (off > 0) { add(this.row(this.expanded.get(i)[off - 1], i, true)); continue; }
      const it = this.item(i);
      add(it ? this.row(it, i, false) : this.placeholderRow());
    }
    if (keep) {
      const again = keep.n ? this.body.querySelector(`.row[data-n="${keep.n}"] [data-id-token="${CSS.escape(keep.token)}"]`) : null;
      (again || this.root).focus({ preventScroll: true });
    }
    this.root.setAttribute("aria-rowcount", String(totalRows));
    this.top.style.height = R0 * ROW + "px";
    this.bottom.style.height = Math.max(0, totalRows - R0 - rendered) * ROW + "px";
    this.firstRendered = first;
  }

  placeholderRow() {
    const r = el("div", "row");
    r.setAttribute("role", "row");
    const n = el("span", "n", "…");
    n.setAttribute("role", "rowheader");
    r.appendChild(n);
    return r;
  }

  // row builds exactly the DOM in the design's submission.html.
  row(it, entryIndex, isFrame) {
    const r = el("div", "row" + (isFrame || it.frame ? " frame" : ""));
    r.setAttribute("role", "row");
    r.dataset.e = String(entryIndex);
    r.dataset.n = String(it.n);
    r.dataset.raw = it.raw || this.reconstruct(it);
    if (entryIndex === this.cursor && !isFrame) r.classList.add("cursor");
    if (!isFrame && !it.frame && (it.lvl === "E" || it.lvl === "W")) r.classList.add("lv-" + it.lvl);
    if (this.selected.has(entryIndex)) { r.classList.add("sel"); r.setAttribute("aria-selected", "true"); }
    const cell = (c) => { c.setAttribute("role", "gridcell"); r.appendChild(c); return c; };

    const n = el("span", "n");
    n.setAttribute("role", "rowheader");
    const ev = it.dot;
    if (ev && !isFrame && this.shows(ev)) {
      const dot = el("i", "dot sev-" + ev.severity);
      dot.title = ev.summary;
      n.appendChild(dot);
    }
    n.appendChild(document.createTextNode(String(it.n)));
    r.appendChild(n);

    if (it.lvl === "M") {
      r.classList.add("marker-row");
      cell(el("span", "msg marker", it.msg));
      return r;
    }

    const ts = el("span", "ts", timeOnly(it.ts));
    ts.title = it.ts || "";
    cell(ts);

    // a platform whose lines carry no thread (a lone iOS file) shows an
    // empty column, not "[]"; a named process shows as "[NSE]"
    const thr = el("span", "thr", this.state.section === "logcat" || !it.thr ? it.thr || "" : `[${it.thr}]`);
    thr.title = it.thr ? this.threadTitle(it.thr) : "";
    cell(thr);

    const lc = "lvl-" + it.lvl;
    cell(el("span", "lvl " + lc, it.lvl));
    const tag = el("span", "tag " + lc);
    tag.dataset.tag = it.tag;
    if (it.tagMapped) {
      // the class the build's mapping names (13.1) in place of the
      // letters; the filter and a copy still go by the letters
      tag.classList.add("tag-mapped");
      this.highlightInto(tag, it.tagName);
      tag.title = `${it.tagName}, the class tag ${it.tag} stands for in this build's mapping · Filter by tag ${it.tag}`;
    } else {
      this.highlightInto(tag, it.tag);
      tag.title = "Filter by tag " + it.tag;
    }
    if (it.tagName && !it.tagMapped) {
      // the name this log's stack frames give an obfuscated tag (10.3):
      // beside it, never instead of it — the filter and a copy keep the tag
      tag.appendChild(el("span", "tag-name", ` (${it.tagName})`));
      tag.title += ` · ${it.tagName}, as this log's stack frames name it`;
    }
    cell(tag);

    const msg = el("span", "msg " + lc);
    this.renderMessage(msg, it.msg, it.n);
    cell(msg);
    // The fold control is the row's last cell, outside .msg: inside it,
    // a long message's ellipsis clipped it out of sight (8.16). The
    // message truncates before it instead. Like the id tokens it is no
    // Tab stop: the grid is one (8.18 n7), and Enter folds the cursor row.
    if (!isFrame && it.stack > 0) {
      const open = this.expanded.has(entryIndex);
      const fold = el("button", "fold");
      fold.type = "button";
      fold.tabIndex = -1;
      fold.setAttribute("aria-expanded", String(open));
      fold.dataset.fold = String(entryIndex);
      fold.appendChild(svgIcon(open ? "i-chevron-down" : "i-chevron-right"));
      // the tail of a cut entry says so (9.2): its lines continue the entry above
      const what = it.cont ? "frames, continued" : "frames";
      fold.appendChild(document.createTextNode(open ? `${it.stack} ${what}` : `+${it.stack} ${what}`));
      cell(el("span", "fold-cell")).appendChild(fold);
    }
    // "Hide lines like this" (11.4): shows on hover and on the cursor row;
    // like the fold it is no Tab stop — h opens it on the cursor row
    if (!isFrame && !it.frame) {
      const hb = el("button", "hide-btn");
      hb.type = "button";
      hb.tabIndex = -1;
      hb.dataset.hideRow = String(entryIndex);
      hb.title = "Hide lines like this (h)";
      hb.setAttribute("aria-label", "Hide lines like this");
      hb.appendChild(svgIcon("i-eye-off"));
      cell(el("span", "hide-cell")).appendChild(hb);
    }
    return r;
  }

  // renderMessage splits the text into plain runs, id tokens, and search
  // hits — text nodes and spans only.
  renderMessage(container, text, lineNo) {
    const spans = [];
    for (const m of text.matchAll(ID_TOKEN)) spans.push({ s: m.index, e: m.index + m[0].length, kind: "id", v: m[0] });
    const hitRe = this.hitRegex();
    if (hitRe) for (const m of text.matchAll(hitRe)) { if (m[0]) spans.push({ s: m.index, e: m.index + m[0].length, kind: "hit" }); }
    spans.sort((a, b) => a.s - b.s || (a.kind === "id" ? -1 : 1));
    const cur = this.matchIdx >= 0 && this.matches[this.matchIdx]?.n === lineNo;

    // build: id tokens may contain hits; hits never contain id tokens (we nest hits inside)
    let pos = 0;
    const emit = (parent, from, to) => {
      if (to <= from) return;
      // hits inside [from,to)
      let p = from;
      for (const h of spans) {
        if (h.kind !== "hit" || h.s < from || h.e > to) continue;
        if (h.s > p) parent.appendChild(document.createTextNode(text.slice(p, h.s)));
        const mark = el("mark", "hit" + (cur ? " cur" : ""), text.slice(h.s, h.e));
        parent.appendChild(mark);
        p = h.e;
      }
      if (p < to) parent.appendChild(document.createTextNode(text.slice(p, to)));
    };
    for (const sp of spans) {
      if (sp.kind !== "id" || sp.s < pos) continue;
      emit(container, pos, sp.s);
      const tok = el("span", "id-token");
      tok.setAttribute("role", "button");
      // roving focus (8.18 n7): the grid is the Tab stop; ← and → reach
      // the cursor row's ids, Enter opens one
      tok.tabIndex = -1;
      tok.dataset.idToken = sp.v;
      emit(tok, sp.s, sp.e);
      container.appendChild(tok);
      pos = sp.e;
    }
    emit(container, pos, text.length);
    if (cur) {
      // only the first hit on the current line is "current"
      const marks = container.querySelectorAll("mark.cur");
      marks.forEach((m, i) => { if (i > 0) m.classList.remove("cur"); });
    }
  }

  hitRegex() {
    const q = this.state.q;
    if (!q) return null;
    try {
      const src = this.state.regex ? q : q.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
      return new RegExp(src, this.state.caseSensitive ? "g" : "gi");
    } catch { return null; }
  }

  threadTitle(thr) {
    if (this.state.section === "logcat") {
      const [pid, tid] = String(thr).trim().split(/\s+/);
      return tid ? `pid ${pid} · tid ${tid}` : String(thr);
    }
    if (thr === "main") return "main";
    const name = this.threads[thr];
    return name ? `${thr} ${name}` : String(thr);
  }

  reconstruct(it) {
    if (it.lvl === "M") return it.msg;
    if (this.state.section === "logcat") return `${it.ts} ${it.thr} ${it.lvl} ${it.tag}: ${it.msg}`;
    return `[${it.ver}] [${String(it.thr).padEnd(5)}] ${it.ts} ${it.lvl} ${it.tag}: ${it.msg}`;
  }

  // ---------- interactions ----------
  bindKeys() {
    this.root.addEventListener("click", (e) => {
      const fold = e.target.closest("[data-fold]");
      if (fold) { this.toggleFold(Number(fold.dataset.fold)); return; }
      const hb = e.target.closest("[data-hide-row]");
      if (hb) { this.openHideMenu(Number(hb.dataset.hideRow), hb); return; }
      const tok = e.target.closest("[data-id-token]");
      if (tok) { this.openRelated(tok.dataset.idToken); return; }
      const tag = e.target.closest(".tag[data-tag]");
      if (tag && (e.altKey || e.ctrlKey || e.metaKey)) { this.addTag(tag.dataset.tag); return; }
      const row = e.target.closest(".row[data-e]");
      // the end of a drag-selection inside one row is a click too; keep
      // the text selected rather than rebuild the rows under it
      if (row && this.nativeSelection()) return;
      if (row) this.select(Number(row.dataset.e), e.shiftKey, e.ctrlKey || e.metaKey);
    });
    this.root.addEventListener("keydown", (e) => {
      if (e.target !== this.root && e.target.closest("input, select, textarea")) return;
      const k = e.key;
      // an id token has focus: it acts as a button and ←/→ walk the row's ids
      const tok = e.target.dataset && e.target.dataset.idToken !== undefined ? e.target : null;
      if (tok && (k === "Enter" || k === " ")) { e.preventDefault(); this.openRelated(tok.dataset.idToken); return; }
      if (tok && (k === "ArrowRight" || k === "ArrowLeft")) { e.preventDefault(); this.stepToken(tok, k === "ArrowRight" ? 1 : -1); return; }
      if (tok && k === "Escape") { e.preventDefault(); this.root.focus({ preventScroll: true }); return; }
      if (k === "ArrowRight" || k === "ArrowLeft") { e.preventDefault(); this.enterRow(k === "ArrowRight" ? 1 : -1); return; }
      if (k === "j" || k === "ArrowDown") { e.preventDefault(); this.moveCursor(1, e.shiftKey); }
      else if (k === "k" || k === "ArrowUp") { e.preventDefault(); this.moveCursor(-1, e.shiftKey); }
      else if (k === "]") { this.jumpEvent(1); }
      else if (k === "[") { this.jumpEvent(-1); }
      else if (k === "Enter" && this.cursor >= 0) { this.toggleFold(this.cursor); }
      else if (k === "/") { e.preventDefault(); this.toolbar.querySelector("#search-input")?.focus(); }
      else if (k === "Escape") { this.closeRelated(); this.selected.clear(); this.render(); }
      else if (k === "w") { this.setWrap(!this.state.wrap); }
      else if (k === "n") { this.setNames(this.state.raw); }
      else if (k === "h" && this.cursor >= 0) {
        e.preventDefault();
        const row = this.body.querySelector(".row.cursor");
        this.openHideMenu(this.cursor, row?.querySelector("[data-hide-row]") || row || this.root);
      }
      else if (k === "?") { this.toggleHelp(); }
      else if (k >= "1" && k <= "5") { this.toggleLevel(LEVELS[Number(k) - 1]); }
      else if ((e.ctrlKey || e.metaKey) && k.toLowerCase() === "c") { this.copySelection(e); }
    });
    document.addEventListener("keydown", (e) => {
      if (e.key === "/" && !e.target.closest("input, select, textarea") && document.activeElement !== this.root) {
        e.preventDefault(); this.toolbar.querySelector("#search-input")?.focus();
      }
    });
  }

  // enterRow moves focus from the grid to the cursor row's first (dir > 0)
  // or last id token, if it has any.
  enterRow(dir) {
    const row = this.body.querySelector(".row.cursor");
    const toks = row ? [...row.querySelectorAll("[data-id-token]")] : [];
    if (!toks.length) return;
    (dir > 0 ? toks[0] : toks[toks.length - 1]).focus({ preventScroll: true });
  }

  // stepToken moves focus to the next or previous id token in the same
  // row; past either end it goes back to the grid.
  stepToken(tok, dir) {
    const toks = [...(tok.closest(".row")?.querySelectorAll("[data-id-token]") || [])];
    const next = toks[toks.indexOf(tok) + dir];
    (next || this.root).focus({ preventScroll: true });
  }

  select(i, extend, toggle) {
    if (extend && this.anchor >= 0) {
      this.selected.clear();
      const [a, b] = this.anchor < i ? [this.anchor, i] : [i, this.anchor];
      for (let x = a; x <= b; x++) this.selected.add(x);
    } else if (toggle) {
      if (this.selected.has(i)) this.selected.delete(i); else this.selected.add(i);
      this.anchor = i;
    } else {
      this.selected.clear();
      this.selected.add(i);
      this.anchor = i;
    }
    this.cursor = i;
    this.render();
  }

  moveCursor(delta, extend) {
    const next = Math.max(0, Math.min(this.matched - 1, (this.cursor < 0 ? (extend ? 0 : -1) : this.cursor) + delta));
    this.cursor = next;
    if (extend) { if (this.anchor < 0) this.anchor = next; this.select(next, true, false); }
    else { this.selected.clear(); this.selected.add(next); this.anchor = next; }
    this.scrollToEntry(next, false);
    this.render();
  }

  scrollToEntry(i, center) {
    const y = (i + this.extraBefore(i)) * ROW;
    const viewH = this.root.clientHeight;
    if (center) this.root.scrollTop = Math.max(0, y - viewH / 2 + ROW / 2);
    else if (y < this.root.scrollTop) this.root.scrollTop = y;
    else if (y + ROW > this.root.scrollTop + viewH) this.root.scrollTop = y + ROW - viewH;
  }

  async toggleFold(entryIndex) {
    if (this.expanded.has(entryIndex)) { this.expanded.delete(entryIndex); this.render(); return; }
    const it = this.item(entryIndex);
    if (!it || !(it.stack > 0)) return;
    try {
      await this.expand(entryIndex, it);
      this.render();
    } catch (err) { this.showError(err); }
  }

  // expand fetches an entry's frames and records them as expanded.
  async expand(entryIndex, it) {
    const data = await this.fetchJSON("lines", this.params({ entry: it.e, fold: 0 }));
    const frames = (data.lines || []).filter((l) => l.n !== it.n);
    this.expanded.set(entryIndex, frames.map((f) => ({ ...f, frame: true })));
  }

  // setEventShown follows a dismiss or restore made in the Events tab
  // (5.6). A dismissed event's dots go at once; the lines on hand are then
  // fetched again, which is what brings a restored event's dots back and
  // lets another event on the same line take its place.
  setEventShown(id, shown) {
    if (shown) this.hiddenEvents.delete(id); else this.hiddenEvents.add(id);
    this.render();
    this.refreshPages();
  }

  shows(ev) {
    return !this.hiddenEvents.has(String(ev.id));
  }

  // refreshPages re-fetches the cached pages near the screen in place and
  // forgets the rest, without moving the scroll, cursor or selection.
  refreshPages() {
    const gen = this.generation;
    const here = Math.floor((this.firstRendered || 0) / PAGE);
    for (const pi of [...this.pages.keys()]) {
      if (Math.abs(pi - here) > 1) { this.pages.delete(pi); continue; }
      this.fetchJSON("lines", this.params({ offset: pi * PAGE, limit: PAGE, fold: 1 })).then((data) => {
        if (gen !== this.generation) return;
        this.pages.set(pi, data.lines || []);
        this.schedule();
      }).catch(() => {});
    }
  }

  // Events: gutter dots are drawn in row(); ] and [ ask the server for the
  // next event line (8.19: the page no longer carries every event).
  async jumpEvent(dir) {
    // ] steps past the whole entry under the cursor, its folded lines
    // included, so a multi-line event never folds back into itself (8.14);
    // [ steps to the event before the entry's first line.
    const it = this.cursor >= 0 ? this.item(this.cursor) : undefined;
    const curLine = it ? Number(it.n) : 0;
    const curEnd = it ? curLine + (Number(it.stack) || 0) : 0;
    const section = this.state.section;
    try {
      const from = dir > 0 ? curEnd : curLine;
      const p = new URLSearchParams({ section, line: String(from), dir: dir > 0 ? "1" : "-1" });
      if (this.state.file) p.set("file", String(this.state.file)); // within the open log (13.2)
      const data = await this.fetchJSON("events/next", p);
      if (data.line > 0 && section === this.state.section) this.jumpToLine(data.line, section);
    } catch (err) { this.showError(err); }
  }

  // jumpToLine asks the server where line n sits in the filtered stream,
  // then scrolls and puts the cursor there.
  async jumpToLine(n, section, focus = true) {
    if (section && section !== this.state.section) this.setSection(section);
    // a line in another log of several opens that log's tab first (13.2);
    // with a search on, the search places the cursor on the line, as it
    // does for ?line= on a fresh page
    const t = this.fileOf(n);
    if (t && this.state.file && t.n !== this.state.file) {
      if (this.state.q) { this.startLine = n; this.setFile(t.n); return; }
      this.setFile(t.n);
    }
    try {
      const data = await this.fetchJSON("lines", this.params({ line: n, limit: PAGE, fold: 1 }));
      const off = data.offset ?? 0;
      const pi = Math.floor(off / PAGE);
      // the response is a window starting at `off`; store it as a page only
      // if aligned, but take the total either way: before the first page has
      // landed the scroll area is sized by `matched`, and a jump that runs
      // ahead of it (?line=N on a fresh page) would otherwise scroll nowhere
      if (off % PAGE === 0) this.pages.set(pi, data.lines || []);
      this.matched = data.matched ?? this.matched;
      this.cursor = off;
      this.selected.clear(); this.selected.add(off); this.anchor = off;
      // render first: the spacers it sizes are what makes the scroll area
      // tall enough for the jump, and on a fresh page nothing has drawn yet
      this.render();
      // a line inside a folded stack is shown, not hidden (9.7 N7): the
      // entry is expanded and the window lands on that frame's row
      const head = (data.lines || [])[0];
      let frameRow = 0;
      if (head && head.n !== n && head.stack > 0) {
        if (!this.expanded.has(off)) await this.expand(off, head);
        frameRow = Math.max(0, Math.min(n - head.n, (this.expanded.get(off) || []).length));
      }
      if (frameRow) {
        const R = off + this.extraBefore(off) + frameRow;
        this.root.scrollTop = Math.max(0, R * ROW - this.root.clientHeight / 2 + ROW / 2);
      } else {
        this.scrollToEntry(off, true);
      }
      this.render();
      if (focus) this.root.focus({ preventScroll: true });
    } catch (err) { this.showError(err); }
  }

  // ---------- search ----------
  // Two layers. Highlighting is client-side and instant: every render marks
  // the query in the rows that are on screen (hitRegex), so typing shows
  // results immediately. Counting and jumping use the server, which scans
  // the whole log in one pass (budget 150 ms for 15 MB) and says for each
  // match whether the current filters would show it; that call is debounced
  // while typing and superseded by a newer query. The URL only mirrors the
  // query so a search is shareable and survives the back button.

  setQuery(q) {
    this.state.q = q;
    const input = this.toolbar.querySelector("#search-input");
    if (input && input.value !== q) input.value = q;
    const clear = this.toolbar.querySelector("[data-search-clear]");
    if (clear) clear.hidden = !q;
    this.writeURL();
    this.runSearch();
  }

  async runSearch() {
    const box = this.toolbar.querySelector("#search-matches");
    const q = this.state.q;
    const gen = ++this.searchGen;
    this.matches = [];
    this.visible = [];
    this.matchIdx = -1;
    this.matchPos = -1;
    this.lastSearch = null;
    this.searched = q;
    const show = (text) => { if (box) { box.hidden = !text; box.textContent = text || ""; } };

    if (!q) { show(""); this.render(); return; }
    if (this.state.regex && !this.hitRegex()) { show("Invalid regular expression"); this.render(); return; }
    if ([...q].length < 2) { show(""); this.render(); return; } // highlight only; counting needs 2+

    let data;
    try {
      data = await this.fetchJSON("search", this.params({
        q, regex: this.state.regex ? "1" : "0", case: this.state.caseSensitive ? "1" : "0", limit: "500",
      }));
    } catch (err) {
      if (gen !== this.searchGen) return;
      if (err.message === "signed out") return;
      show(err.status === 404 || err.status === 501 ? "Search is not available yet" : (err.message || "Search failed"));
      if (this.startLine) { const n = this.startLine; this.startLine = 0; this.jumpToLine(n, this.state.section, false); return; }
      this.render();
      return;
    }
    if (gen !== this.searchGen) return; // a newer query took over
    this.lastSearch = data;
    this.matches = data.matches || [];
    this.visible = this.matches.map((m, i) => (m.v ? i : -1)).filter((i) => i >= 0);
    this.renderMatchBox(box);
    if (this.startLine) { this.startAtLine(this.startLine); this.startLine = 0; return; }
    if (this.visible.length) this.stepMatch(1, false); else this.render();
  }

  // startAtLine positions the viewer on the line named by ?line=N. When a
  // search is pre-filled too, the match nearest that line becomes the
  // current one, so the counter and the cursor agree.
  startAtLine(n) {
    if (!this.visible.length) { this.jumpToLine(n, this.state.section, false); return; }
    let best = 0;
    for (let i = 1; i < this.visible.length; i++) {
      if (Math.abs(this.matches[this.visible[i]].n - n) < Math.abs(this.matches[this.visible[best]].n - n)) best = i;
    }
    this.matchPos = best - 1;
    this.stepMatch(1, false);
  }

  renderMatchBox(box) {
    if (!box) return;
    const data = this.lastSearch;
    box.textContent = "";
    if (!data) { box.hidden = true; return; }
    box.hidden = false;
    const n = data.total, vis = data.visible, hidden = n - vis;
    if (!n) { box.appendChild(document.createTextNode("No matches")); return; }
    let text = "";
    if (this.matchPos >= 0 && vis) text = `${this.matchPos + 1} of `;
    text += `${n}${data.truncated ? "+" : ""} ${n === 1 ? "match" : "matches"}`;
    if (hidden > 0) text += `, ${hidden} hidden by filters`;
    box.appendChild(document.createTextNode(text + " "));
    if (vis) {
      const prev = el("button", "btn btn-quiet btn-sm btn-icon"); prev.type = "button"; prev.dataset.matchPrev = "1"; prev.setAttribute("aria-label", "Previous match"); prev.appendChild(svgIcon("i-chevron-up"));
      const next = el("button", "btn btn-quiet btn-sm btn-icon"); next.type = "button"; next.dataset.matchNext = "1"; next.setAttribute("aria-label", "Next match"); next.appendChild(svgIcon("i-chevron-down"));
      box.append(prev, next);
    }
    if (hidden > 0) {
      const show = el("button", "btn btn-quiet btn-sm", "Show all"); show.type = "button";
      show.addEventListener("click", () => this.clearFilters("Filters cleared to show every match."));
      box.appendChild(show);
    }
  }

  // stepMatch moves through the matches the filters show; the server tells
  // us where the match sits under those filters, so nothing is cleared.
  stepMatch(dir, focus = false) {
    if (!this.visible.length) return;
    this.matchPos = (this.matchPos + dir + this.visible.length) % this.visible.length;
    this.matchIdx = this.visible[this.matchPos];
    this.renderMatchBox(this.toolbar.querySelector("#search-matches"));
    this.jumpToLine(this.matches[this.matchIdx].n, this.state.section, focus);
  }

  clearFilters(reason) {
    this.state.levels = new Set(LEVELS);
    this.state.tags.clear();
    this.state.thread = "";
    this.state.version = "";
    this.state.hide.clear();
    this.state.only = "";
    this.state.xtags.clear();
    this.state.xthreads.clear();
    this.state.xversions.clear();
    this.renderHideChips();
    for (const b of this.toolbar.querySelectorAll("[data-level]")) b.setAttribute("aria-pressed", "true");
    for (const c of this.toolbar.querySelectorAll("#tag-chips .chip:not(.chip-add)")) c.remove();
    const th = this.toolbar.querySelector("#thread-select"); if (th) th.value = "";
    const ve = this.toolbar.querySelector("#version-select"); if (ve) ve.value = "";
    if (reason) this.flash(reason);
    this.reload(true);
    if (this.state.q) this.runSearch();
  }

  flash(text, action) {
    for (const old of this.toolbar.querySelectorAll(":scope > .notice[data-flash]")) if (old.firstChild?.textContent === text) old.remove();
    const n = el("div", "notice notice-info", text);
    n.dataset.flash = "1";
    n.setAttribute("role", "status");
    if (action) {
      // an Undo beside the sentence (11.4)
      const b = el("button", "btn btn-quiet btn-sm", action.label);
      b.type = "button";
      b.addEventListener("click", () => { n.remove(); action.run(); });
      n.appendChild(b);
    }
    const x = el("button", "x"); x.type = "button"; x.setAttribute("aria-label", "Dismiss"); x.dataset.noticeDismiss = "1"; x.appendChild(svgIcon("i-x"));
    n.appendChild(x);
    this.toolbar.appendChild(n);
    setTimeout(() => n.remove(), 6000);
  }

  // highlightInto fills container with text, wrapping every query hit in a
  // mark — text nodes and spans only.
  highlightInto(container, text) {
    const re = this.hitRegex();
    if (!re || !text) { container.textContent = text || ""; return; }
    let pos = 0;
    for (const m of text.matchAll(re)) {
      if (!m[0]) continue;
      if (m.index > pos) container.appendChild(document.createTextNode(text.slice(pos, m.index)));
      container.appendChild(el("mark", "hit", m[0]));
      pos = m.index + m[0].length;
    }
    if (pos < text.length) container.appendChild(document.createTextNode(text.slice(pos)));
  }

  // ---------- related-lines drawer ----------
  async openRelated(token) {
    // remember what opened the drawer, so closing it puts focus back there
    // (8.18 n10); an id token in the grid is found again by line, since a
    // render may have rebuilt it meanwhile
    const prev = this.drawer ? this.drawerOpener : null;
    this.closeRelated(false);
    const a = document.activeElement;
    this.drawerOpener = prev || (a && a !== document.body ? { el: a, n: a.closest?.("#viewer .row")?.dataset.n, token: a.dataset?.idToken } : null);
    const drawer = el("aside", "drawer");
    drawer.setAttribute("role", "dialog");
    drawer.setAttribute("aria-modal", "true");
    drawer.setAttribute("aria-label", "Related lines");
    const head = el("div", "drawer-head");
    const h2 = el("h2", "mono", token); h2.title = token;
    const close = el("button", "btn btn-quiet btn-sm btn-icon"); close.type = "button"; close.setAttribute("aria-label", "Close"); close.appendChild(svgIcon("i-x"));
    close.addEventListener("click", () => this.closeRelated());
    head.append(h2, close);
    const body = el("div", "drawer-body");
    body.appendChild(el("div", "drawer-section", "Loading…"));
    drawer.append(head, body);
    this.wrap.appendChild(drawer);
    this.drawer = drawer;
    // focus the dialog itself: the Enter that opened it must not also
    // press a button inside it
    drawer.tabIndex = -1;
    drawer.focus();
    drawer.addEventListener("keydown", (e) => {
      if (e.key === "Escape") { e.preventDefault(); this.closeRelated(); return; }
      if (e.key === "Tab") trapTab(e, drawer);
    });

    const params = new URLSearchParams(token.startsWith("JOB::") ? { job: token } : { recipient: token.replace("RecipientId::", "") });
    if (this.state.raw) params.set("names", "raw");
    try {
      const data = await this.fetchJSON("related", params);
      body.textContent = "";
      const lines = data.lines || [];
      const sec = el("div", "drawer-section");
      sec.appendChild(el("h3", "", `${lines.length} ${lines.length === 1 ? "line" : "lines"} in this log`));
      const mini = el("div", "viewer mini");
      for (const it of lines) {
        const r = this.row(it, -1, false);
        r.addEventListener("click", () => this.jumpToLine(it.n, this.state.section));
        mini.appendChild(r);
      }
      sec.appendChild(mini);
      body.appendChild(sec);
      for (const job of data.jobs || []) {
        const js = el("div", "drawer-section");
        js.appendChild(el("h3", "", "Job spec from JOBS section"));
        const dl = el("dl", "kv");
        const add = (k, v) => { dl.appendChild(el("dt", "", k)); dl.appendChild(el("dd", "", String(v))); };
        add("factoryKey", job.factory_key); add("queueKey", job.queue_key);
        for (const c of job.constraints || []) add("constraint", c.factory_key + (c.memory_only ? " (memory only)" : ""));
        add("runAttempt", job.run_attempt); add("maxAttempts", job.max_attempts); add("lifespan", job.lifespan);
        add("nextRunAttemptTime", job.next_run); add("isRunning", job.is_running); add("memoryOnly", job.memory_only);
        js.appendChild(dl);
        body.appendChild(js);
      }
      const actions = el("div", "drawer-section drawer-actions");
      const filter = el("button", "btn btn-sm", "Filter log to this id"); filter.type = "button";
      filter.addEventListener("click", () => { this.setQuery(token); this.closeRelated(); });
      const copy = el("button", "btn btn-sm btn-quiet", "Copy id"); copy.type = "button";
      copy.addEventListener("click", () => navigator.clipboard?.writeText(token).catch(() => {}));
      actions.append(filter, copy);
      body.appendChild(actions);
    } catch (err) {
      body.textContent = "";
      body.appendChild(el("div", "drawer-section", err.status === 404 || err.status === 501 ? "Related lines are not available yet." : (err.message || "Could not load related lines.")));
    }
  }

  // closeRelated removes the drawer and, unless another is replacing it,
  // returns focus to what opened it, or to the grid.
  closeRelated(restore = true) {
    if (!this.drawer) return;
    this.drawer.remove();
    this.drawer = null;
    if (!restore) return;
    const o = this.drawerOpener;
    this.drawerOpener = null;
    let target = o && o.el && o.el.isConnected ? o.el : null;
    if (!target && o && o.n && o.token) target = this.body.querySelector(`.row[data-n="${o.n}"] [data-id-token="${CSS.escape(o.token)}"]`);
    target?.focus({ preventScroll: true });
    if (!target || document.activeElement !== target) this.root.focus({ preventScroll: true });
  }

  // ---------- copy ----------
  copySelection(e) {
    // a drag-selection of text inside the viewer is what the reader means
    // to copy; the browser copies it (8.18 n8)
    if (this.nativeSelection()) return;
    if (!this.selected.size) return;
    const rows = [...this.selected].sort((a, b) => a - b).map((i) => {
      const it = this.item(i);
      const raw = it ? (it.raw || this.reconstruct(it)) : "";
      const frames = this.expanded.get(i) || [];
      return [raw, ...frames.map((f) => f.raw || this.reconstruct(f))].join("\n");
    });
    e.preventDefault();
    navigator.clipboard?.writeText(rows.join("\n")).catch(() => {});
  }

  // onNativeCopy: a drag-selection that spans rows copies the raw lines
  // it touches, one per line, not one cell per line (9.7 N6). A selection
  // inside one row is the browser's to copy as it stands.
  onNativeCopy(e) {
    const sel = window.getSelection();
    if (!sel || sel.isCollapsed || !sel.rangeCount || !e.clipboardData) return;
    const range = sel.getRangeAt(0);
    const rows = [...this.body.querySelectorAll(".row")].filter((r) => range.intersectsNode(r));
    if (rows.length < 2) return;
    e.clipboardData.setData("text/plain", rows.map((r) => r.dataset.raw || r.textContent).join("\n"));
    e.preventDefault();
  }

  // nativeSelection reports a non-empty text selection inside the viewer.
  nativeSelection() {
    const sel = window.getSelection();
    if (!sel || sel.isCollapsed || !sel.rangeCount || !String(sel).length) return false;
    const r = sel.getRangeAt(0);
    return this.root.contains(r.commonAncestorContainer);
  }

  // ---------- help ----------
  toggleHelp() {
    const existing = document.querySelector(".kbd-overlay");
    if (existing) { existing.remove(); return; }
    // a modal dialog (8.18 n10): focus moves into it, Tab stays in it, and
    // closing it puts focus back where it was
    const opener = document.activeElement;
    const ov = el("div", "kbd-overlay");
    const panel = el("div", "panel");
    panel.setAttribute("role", "dialog");
    panel.setAttribute("aria-modal", "true");
    panel.setAttribute("aria-labelledby", "kbd-overlay-title");
    panel.tabIndex = -1;
    const title = el("h2", "", "Keyboard");
    title.id = "kbd-overlay-title";
    panel.appendChild(title);
    const list = el("div", "kbd-list");
    const rows = [["j / k", "Move the cursor row"], ["] / [", "Next / previous event"], ["Enter", "Expand or fold a stack"], ["← / →", "Move between ids on the cursor row; Enter opens one"], ["/", "Search in log"], ["Enter / Shift+Enter", "Next / previous match"], ["Esc", "Clear selection, close drawer"], ["1 – 5", "Toggle V D I W E"], ["w", "Wrap long lines"], ...(this.toolbar.querySelector("[data-names-toggle]") ? [["n", "Names from the build's mapping, or as the log wrote them"]] : []), ["h", "Hide lines like the cursor row, or its tag"], ["Ctrl+C", "Copy selected raw lines, or the selected text"], [/Mac|iPhone|iPad/.test(navigator.platform) ? "⌘K" : "Ctrl+K", "Search or jump to a report, a signature or a page"], ["?", "This overlay"]];
    for (const [k, d] of rows) { list.appendChild(el("kbd", "kbd", k)); list.appendChild(el("span", "", d)); }
    panel.appendChild(list);
    const close = el("button", "btn btn-sm", "Close"); close.type = "button";
    panel.appendChild(close);
    ov.appendChild(panel);
    // The "?" that opened this is still bubbling towards document, and a
    // listener added now would see it and close the overlay at once; so
    // the listener ignores any event older than the overlay.
    const openedAt = performance.now();
    const shut = () => {
      ov.remove();
      document.removeEventListener("keydown", onKey, true);
      if (opener && opener.isConnected && opener !== document.body) opener.focus({ preventScroll: true }); else this.root.focus({ preventScroll: true });
    };
    const onKey = (e) => {
      if (e.timeStamp <= openedAt) return;
      if (e.key === "Escape" || e.key === "?") { e.preventDefault(); e.stopPropagation(); shut(); return; }
      if (e.key === "Tab") trapTab(e, panel);
    };
    document.addEventListener("keydown", onKey, true);
    ov.addEventListener("click", (e) => { if (e.target === ov) shut(); });
    close.addEventListener("click", shut);
    document.body.appendChild(ov);
    close.focus();
  }
}

// trapTab keeps Tab and Shift+Tab inside a dialog: from its last control
// Tab wraps to the first, and Shift+Tab from the first to the last.
function trapTab(e, box) {
  const f = [...box.querySelectorAll('button, a[href], input, select, textarea, [tabindex]:not([tabindex="-1"])')]
    .filter((x) => x instanceof HTMLElement && !x.disabled && x.offsetParent !== null);
  if (!f.length) { e.preventDefault(); return; }
  const first = f[0], last = f[f.length - 1];
  const inside = box.contains(document.activeElement) && document.activeElement !== box;
  if (e.shiftKey && (document.activeElement === first || !inside)) { e.preventDefault(); last.focus(); }
  else if (!e.shiftKey && (document.activeElement === last || !inside)) { e.preventDefault(); first.focus(); }
}

// timeOnly is the row's time of day in one format for every platform:
// 24-hour HH:MM:SS.mmm as the log wrote it, the device's own clock.
// Android writes "13:02:28.702", iOS "2026/09/05 13:26:53:658" with a
// colon before the milliseconds (8.18 c8); the full stamp is the title.
function timeOnly(ts) {
  if (!ts) return "";
  const m = /(\d\d:\d\d:\d\d)[.:](\d{3})/.exec(ts);
  return m ? `${m[1]}.${m[2]}` : ts;
}

// hideLabel is what a hide's chip and Hidden row name: the server's label,
// else the tag, thread or version itself (11.4, 12.2)
function hideLabel(h) {
  return h.label || (h.kind === "sig" || h.kind === "only" ? "lines like one row" : h.key);
}

// showAgain names a hide's ×; a thread or a version says which it is, as
// "main" or a number alone would not
function showAgain(h) {
  if (h.kind === "only") return "Show everything again, not only " + hideLabel(h);
  return "Show again: " + (h.kind === "thread" || h.kind === "version" ? h.kind + " " : "") + hideLabel(h);
}

// fmt groups a count with English digits whatever the browser's locale
// (n13): the viewer's numbers read the same as the log's.
// plural is "1 line", "212 lines"
function plural(n, one, many) {
  return `${fmt(n)} ${n === 1 ? one : many}`;
}

function fmt(n) {
  return Number(n).toLocaleString("en-US");
}
