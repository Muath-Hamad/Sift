// timeline.js — the submissions timeline (task 3.3, §12, design spec §9).
// A stacked bar per hour/day/week bucket, drawn as .tl-col columns in the
// .timeline-canvas grid (the design's markup; components.css styles it).
// Columns and bars are built with createElement — no innerHTML, so log-
// derived ids never reach the parser. The data comes from GET
// /api/timeline, computed server-side from the submissions table; this
// module only draws it and turns a click, a drag, the wheel or the arrow
// keys into a from/to window on the filter form, which htmx already
// refreshes the list from.

const DAY = 86_400_000;
const HOUR = 3_600_000;
const WEEK = 7 * DAY;
const BODY = 142; // px available for bars: 160 canvas − 18 for x labels
const SIZE = { hour: HOUR, day: DAY, week: WEEK };

// weekStart is the weekday the viewer's locale begins a week on, 0 =
// Sunday, the way the server's `wkst` reads it; Monday when the browser
// cannot say.
function weekStart() {
  try {
    const loc = new Intl.Locale(navigator.language || "en");
    const info = (loc.getWeekInfo && loc.getWeekInfo()) || loc.weekInfo;
    if (info && info.firstDay) return info.firstDay % 7; // 1 = Mon … 7 = Sun
  } catch {
    // fall through
  }
  return 1;
}

const el = (tag, cls, text) => {
  const e = document.createElement(tag);
  if (cls) e.className = cls;
  if (text !== undefined) e.textContent = text;
  return e;
};

function Timeline(root) {
  this.root = root;
  this.form = document.getElementById("filters");
  this.selLine = document.querySelector("[data-tl-selected]");
  this.tz = -new Date().getTimezoneOffset(); // minutes east of UTC
  this.wkst = weekStart();
  this.data = null;
  this.sig = null;      // last fetched (mode,from,to) so we skip redundant fetches
  this.drag = null;     // {from} bucket start while dragging
  this.reduced = matchMedia("(prefers-reduced-motion: reduce)").matches;

  this.tooltip = el("div", "tooltip");
  this.tooltip.hidden = true;
  this.root.appendChild(this.tooltip);

  this.bind();
  this.refresh();
}

// param reads filter state from the form first — it is set synchronously
// when a control changes, while htmx updates the URL only after the list
// swap — and falls back to the URL on first load.
Timeline.prototype.param = function (name) {
  const i = this.form?.querySelector(`input[name="${name}"], select[name="${name}"]`);
  if (i) return i.value || "";
  return new URLSearchParams(location.search).get(name) || "";
};

// window derives [from,to] ms from the URL: an explicit custom window, a
// preset relative to now, or open (0,0) for "All" so the server fits it.
Timeline.prototype.window = function () {
  const mode = this.param("mode") === "content" ? "content" : "upload";
  const from = Number(this.param("from")) || 0;
  const to = Number(this.param("to")) || 0;
  if (from && to) return { mode, from, to };
  const range = this.param("range") || "all";
  const now = Date.now();
  const days = { "7d": 7, "30d": 30, "90d": 90 }[range];
  if (days) return { mode, from: now - days * DAY, to: now };
  return { mode, from: 0, to: 0 }; // all
};

Timeline.prototype.refresh = async function () {
  const win = this.window();
  // the server picks hour/day/week so every column fits this width (§9)
  const width = this.root.clientWidth;
  const sig = win.mode + ":" + win.from + ":" + win.to + ":" + width;
  if (sig === this.sig && this.data) {
    this.render();
    return;
  }
  const p = new URLSearchParams({ mode: win.mode, tz: String(this.tz), wkst: String(this.wkst) });
  if (width) p.set("width", String(width));
  if (win.from) p.set("from", String(win.from));
  if (win.to) p.set("to", String(win.to));
  try {
    const res = await fetch("/api/timeline?" + p, { headers: { "HX-Request": "true" } });
    if (!res.ok) throw new Error(String(res.status));
    this.data = await res.json();
    this.sig = sig;
  } catch {
    this.data = { bucket: "day", from: 0, to: 0, buckets: [] };
    this.sig = null;
  }
  this.render();
};

Timeline.prototype.render = function () {
  const d = this.data;
  this.root.textContent = "";
  this.root.appendChild(this.tooltip);
  this.tooltip.hidden = true;
  if (!d || !d.from || !d.to) {
    this.root.appendChild(el("div", "tl-empty", "No submissions in this range"));
    this.renderSelectedLine(0);
    return;
  }
  const size = SIZE[d.bucket] || DAY;
  const byT = new Map(d.buckets.map((b) => [b.t, b]));
  let max = 1;
  for (const b of d.buckets) max = Math.max(max, b.total);

  // the max line, faint, with the number at its right end
  const maxLine = el("div", "tl-max");
  maxLine.style.bottom = 18 + BODY + "px";
  maxLine.appendChild(el("span", null, String(max)));
  this.root.appendChild(maxLine);

  // one column per bucket across the whole window, empties included, so
  // the grid spacing is even
  const count = Math.round((d.to - d.from) / size) + 1;
  const step = labelStep(count, this.root.clientWidth, size);
  const [sel0, sel1] = this.selection(size);
  this.cols = [];
  for (let i = 0; i < count; i++) {
    const t = d.from + i * size;
    const date = new Date(t);
    const monthStart = isMonthStart(date, size);
    const col = el("div", "tl-col" + (monthStart ? " month" : ""));
    col.dataset.t = String(t);
    const b = byT.get(t);
    if (b) {
      for (const sev of ["critical", "high", "medium", "low", "clean"]) {
        const n = b[sev];
        if (!n) continue;
        const bar = el("i", sev);
        bar.style.height = Math.max(2, Math.round((n / max) * BODY)) + "px";
        col.appendChild(bar);
      }
    }
    if (sel0 !== null && t >= sel0 && t <= sel1) col.classList.add("sel");
    if (i % step === 0) {
      // the first and the last labels align inward so the canvas never
      // overflows sideways (8.20)
      const edge = i === 0 ? " start" : i + step >= count ? " end" : "";
      col.appendChild(el("span", "x" + edge, axisLabel(date, size)));
    }
    this.root.appendChild(col);
    this.cols.push(col);
  }

  // an axis with no submissions still shows the sentence, centered (§9)
  if (!d.buckets.length) {
    this.root.appendChild(el("div", "tl-empty", "No submissions in this range"));
  }

  // the translucent selection band over the selected columns
  if (sel0 !== null) {
    const first = this.cols.find((c) => Number(c.dataset.t) >= sel0);
    let last = null;
    for (const c of this.cols) if (Number(c.dataset.t) <= sel1) last = c;
    if (first && last) {
      const cr = this.root.getBoundingClientRect();
      const a = first.getBoundingClientRect(), z = last.getBoundingClientRect();
      const band = el("div", "tl-sel");
      band.style.left = a.left - cr.left + "px";
      band.style.width = z.right - a.left + "px";
      this.root.appendChild(band);
    }
  }
  this.renderSelectedLine(this.countSelected(byT, sel0, sel1));
};

Timeline.prototype.countSelected = function (byT, sel0, sel1) {
  if (sel0 === null) return 0;
  const ids = new Set();
  for (const b of this.data.buckets) if (b.t >= sel0 && b.t <= sel1) for (const id of b.ids || []) ids.add(id);
  return ids.size;
};

// selection returns the starts of the first and last buckets the custom
// from/to overlaps, or [null,null] when a preset (whole range) is active.
// Overlap, not containment: a day chosen elsewhere still lights the week
// column that holds it.
Timeline.prototype.selection = function (size) {
  const from = Number(this.param("from")) || 0;
  const to = Number(this.param("to")) || 0;
  if (!from || !to || to <= from) return [null, null];
  const base = this.data.from;
  const first = base + Math.floor((from - base) / size) * size;
  const last = base + Math.floor((to - 1 - base) / size) * size;
  return [first, last];
};

Timeline.prototype.renderSelectedLine = function (n) {
  if (!this.selLine) return;
  const from = Number(this.param("from")) || 0;
  const to = Number(this.param("to")) || 0;
  if (!from || !to) {
    this.selLine.hidden = true;
    this.selLine.textContent = "";
    return;
  }
  this.selLine.hidden = false;
  this.selLine.textContent = "";
  const a = new Date(from), b = new Date(to - 1);
  const label = sameDay(a, b) ? fmtDay(a) : fmtDay(a) + " – " + fmtDay(b);
  this.selLine.appendChild(document.createTextNode(`Selected: ${label} · ${n} ${n === 1 ? "submission" : "submissions"}`));
  const clear = el("button", "btn btn-quiet btn-sm", "Clear");
  clear.type = "button";
  clear.addEventListener("click", () => this.clear());
  this.selLine.appendChild(clear);
};

// ---- turning gestures into a from/to window on the filter form ----

Timeline.prototype.commit = function (from, to) {
  this.setInput("range", "custom");
  this.setInput("from", String(from));
  this.setInput("to", String(to));
  this.fire();
};

Timeline.prototype.clear = function () {
  this.setInput("range", "all");
  this.removeInput("from");
  this.removeInput("to");
  this.fire();
};

Timeline.prototype.setInput = function (name, value) {
  let i = this.form?.querySelector(`input[name="${name}"]`);
  if (!i && this.form) {
    i = el("input");
    i.type = "hidden";
    i.name = name;
    this.form.prepend(i);
  }
  if (i) i.value = value;
};

Timeline.prototype.removeInput = function (name) {
  this.form?.querySelector(`input[name="${name}"]`)?.remove();
};

// fire triggers the list's htmx refresh and re-syncs the timeline. The
// change event bubbles to #filters, whose hx-trigger includes "change".
Timeline.prototype.fire = function () {
  const anchor = this.form?.querySelector('input[name="mode"]') || this.form;
  anchor?.dispatchEvent(new Event("change", { bubbles: true }));
  this.refresh();
};

Timeline.prototype.bucketSize = function () {
  return (this.data && SIZE[this.data.bucket]) || DAY;
};

Timeline.prototype.colAt = function (clientX) {
  for (const c of this.cols || []) {
    const r = c.getBoundingClientRect();
    if (clientX >= r.left && clientX <= r.right) return c;
  }
  return null;
};

Timeline.prototype.bind = function () {
  const size = () => this.bucketSize();

  this.root.addEventListener("pointermove", (e) => {
    const col = this.colAt(e.clientX);
    for (const c of this.cols || []) c.classList.toggle("hover", c === col);
    if (!col) { this.tooltip.hidden = true; return; }
    if (this.drag) {
      const a = Math.min(this.drag.from, Number(col.dataset.t));
      const b = Math.max(this.drag.from, Number(col.dataset.t));
      for (const c of this.cols) {
        const t = Number(c.dataset.t);
        c.classList.toggle("sel", t >= a && t <= b);
      }
    }
    this.showTooltip(col, e);
  });
  this.root.addEventListener("pointerleave", () => {
    this.tooltip.hidden = true;
    for (const c of this.cols || []) c.classList.remove("hover");
  });
  this.root.addEventListener("pointerdown", (e) => {
    const col = this.colAt(e.clientX);
    if (!col) return;
    e.preventDefault();
    this.root.focus();
    this.drag = { from: Number(col.dataset.t) };
    this.root.setPointerCapture?.(e.pointerId);
  });
  this.root.addEventListener("pointerup", (e) => {
    if (!this.drag) return;
    const col = this.colAt(e.clientX);
    const end = col ? Number(col.dataset.t) : this.drag.from;
    const a = Math.min(this.drag.from, end);
    const b = Math.max(this.drag.from, end);
    this.drag = null;
    this.commit(a, b + size());
  });

  this.root.addEventListener("wheel", (e) => {
    if (!this.data || !this.data.from) return;
    e.preventDefault();
    const from = this.data.from, to = this.data.to + size();
    const r = this.root.getBoundingClientRect();
    const frac = Math.min(1, Math.max(0, (e.clientX - r.left) / r.width));
    const pivot = from + (to - from) * frac;
    const factor = e.deltaY < 0 ? 0.5 : 2; // wheel up zooms in
    const half = ((to - from) * factor) / 2;
    let nf = Math.round(pivot - half), nt = Math.round(pivot + half);
    const now = Date.now();
    if (nt > now) nt = now;
    if (nf < 0) nf = 0;
    if (nt - nf < HOUR) return;
    this.commit(nf, nt);
  }, { passive: false });

  this.root.addEventListener("keydown", (e) => {
    const s = size();
    const from = Number(this.param("from")) || 0;
    const to = Number(this.param("to")) || 0;
    if (e.key === "ArrowLeft" || e.key === "ArrowRight") {
      e.preventDefault();
      const dir = e.key === "ArrowLeft" ? -1 : 1;
      let start;
      if (from && to) start = (dir < 0 ? from : to - s) + dir * s;
      else start = dir < 0 ? this.data.to : this.data.from;
      // don't pin at the visible edge — arrowing past it shifts the
      // window, which the next fetch refits; only stop at now and 0.
      const now = Date.now();
      if (start + s > now) start = now - s;
      if (start < 0) start = 0;
      this.commit(start, start + s);
    } else if (e.key === "Escape" && from && to) {
      e.preventDefault();
      this.clear();
    }
  });

  // a new canvas width can change which bucket fits: refetch, debounced
  if (typeof ResizeObserver === "function") {
    let w = this.root.clientWidth, timer = 0;
    new ResizeObserver(() => {
      if (this.root.clientWidth === w) return;
      w = this.root.clientWidth;
      clearTimeout(timer);
      timer = setTimeout(() => this.refresh(), 150);
    }).observe(this.root);
  }

  // redraw when the filters change (range/mode buttons) or the list swaps
  this.form?.addEventListener("change", () => this.refresh());
  document.body.addEventListener("htmx:afterSwap", (e) => {
    if (e.target && e.target.id === "submissions-list") this.refresh();
  });
};

Timeline.prototype.showTooltip = function (col, e) {
  const t = Number(col.dataset.t);
  const b = (this.data.buckets || []).find((x) => x.t === t);
  const label = bucketLabel(new Date(t), this.bucketSize());
  let text = label + " · ";
  if (!b || !b.total) {
    text += "no submissions";
  } else {
    text += `${b.total} ${b.total === 1 ? "submission" : "submissions"}`;
    const parts = [];
    for (const sev of ["critical", "high", "medium", "low", "clean"]) if (b[sev]) parts.push(`${b[sev]} ${sev}`);
    if (parts.length) text += " · " + parts.join(", ");
  }
  this.tooltip.textContent = text;
  this.tooltip.hidden = false;
  const cr = this.root.getBoundingClientRect();
  const x = Math.min(cr.width - 8, Math.max(8, e.clientX - cr.left));
  this.tooltip.style.left = x + "px";
  this.tooltip.style.transform = "translateX(-50%)";
  this.tooltip.style.top = "6px";
};

// ---- small date helpers, all in the browser's own zone ----
function labelStep(count, width, size) {
  // at most ~14 labels, fewer on a narrow canvas, so they never overlap;
  // a week label ("Sep 14") needs more room than a day number
  const room = size === WEEK ? 56 : 32;
  const most = Math.max(1, Math.min(14, Math.floor((width || 0) / room) || 14));
  return Math.max(1, Math.ceil(count / most));
}
// isMonthStart: the bucket holds the first of a month (the stronger tick)
function isMonthStart(date, size) {
  if (size === WEEK) {
    const last = new Date(date.getTime() + 6 * DAY);
    return date.getDate() === 1 || last.getMonth() !== date.getMonth();
  }
  if (size === HOUR) return date.getHours() === 0 && date.getDate() === 1;
  return date.getDate() === 1;
}
function axisLabel(date, size) {
  if (size === WEEK) return fmtDay(date);
  if (size === HOUR) return date.getHours() === 0 ? fmtDay(date) : String(date.getHours());
  return date.getDate() === 1 ? date.toLocaleString(undefined, { month: "short" }) : String(date.getDate());
}
// bucketLabel names one bucket in the tooltip and the selected line
function bucketLabel(date, size) {
  if (size === WEEK) return "Week of " + fmtDay(date);
  if (size === HOUR) return fmtHour(date);
  return fmtDay(date);
}
function fmtDay(d) {
  return d.toLocaleString(undefined, { month: "short", day: "numeric" });
}
function fmtHour(d) {
  return d.toLocaleString(undefined, { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit", hour12: false });
}
function sameDay(a, b) {
  return a.getFullYear() === b.getFullYear() && a.getMonth() === b.getMonth() && a.getDate() === b.getDate();
}

// start it — after the prototype is fully defined above
const canvas = document.querySelector("[data-timeline]");
if (canvas) new Timeline(canvas);
