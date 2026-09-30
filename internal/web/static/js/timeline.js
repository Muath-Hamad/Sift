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
const BODY = 142; // px available for bars when the canvas cannot be measured

// body is the height the bars may take: the canvas's own, less the band
// its bottom padding keeps for the x labels. Measured, not assumed, so the
// stylesheet can size the canvas (task 11.1) without the labels falling
// off its edge.
function body(canvas) {
  const cs = getComputedStyle(canvas);
  const h = canvas.clientHeight - parseFloat(cs.paddingTop || "0") - parseFloat(cs.paddingBottom || "0");
  return h > 20 ? h : BODY;
}
function labelBand(canvas) {
  return parseFloat(getComputedStyle(canvas).paddingBottom || "18") || 18;
}
const MONTH = 30 * DAY; // a month's nominal width; real month starts come from nextT
const SIZE = { hour: HOUR, day: DAY, week: WEEK, month: MONTH };

// nextT is the start of the bucket after the one starting at t: a fixed
// step for hours, days and weeks, the next calendar month for months
// (9.4), in the browser's own zone like the server's keys.
function nextT(t, bucket, dir = 1) {
  if (bucket === "month") {
    const d = new Date(t);
    d.setMonth(d.getMonth() + dir);
    return d.getTime();
  }
  return t + dir * (SIZE[bucket] || DAY);
}
const TIP_DELAY = 300; // ms before a column's tooltip shows (design spec §6)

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

// window derives the canvas's [from,to] ms: the pinned view while a
// selection made on the canvas is active (a click, drag or arrow selects
// inside what is drawn; it does not redraw the canvas as that one
// selection), else an explicit custom window from the URL, a preset
// relative to now, or open (0,0) for "All" so the server fits it.
Timeline.prototype.window = function () {
  const mode = this.param("mode") === "content" ? "content" : "upload";
  if (this.param("range") !== "custom") this.view = null; // a preset won
  if (this.view) return { mode, from: this.view.from, to: this.view.to };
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
  this.shown = { from: win.from, to: win.to };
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
  this.hideTip();
  if (!d || !d.from || !d.to) {
    this.root.appendChild(el("div", "tl-empty", "No submissions in this range"));
    this.renderSelectedLine(0);
    return;
  }
  const size = SIZE[d.bucket] || DAY;
  const bucket = SIZE[d.bucket] ? d.bucket : "day";
  const byT = new Map(d.buckets.map((b) => [b.t, b]));
  // a range that crosses a year is dated with it (9.4)
  const multiYear = new Date(d.from).getFullYear() !== new Date(d.to).getFullYear();
  let max = 1;
  for (const b of d.buckets) max = Math.max(max, b.total);
  const barRoom = body(this.root);

  // the max line, faint, with the number at its right end; an empty
  // window has no max to mark
  if (d.buckets.length) {
    const maxLine = el("div", "tl-max");
    maxLine.style.bottom = labelBand(this.root) + barRoom + "px";
    maxLine.appendChild(el("span", null, String(max)));
    this.root.appendChild(maxLine);
  }

  // one column per bucket across the whole window, empties included, so
  // the grid spacing is even; the starts are walked, since months vary
  const starts = [];
  for (let t = d.from, guard = 0; t <= d.to && guard < 5000; t = nextT(t, bucket), guard++) starts.push(t);
  this.starts = starts;
  const count = starts.length;
  const step = labelStep(count, this.root.clientWidth, size);
  const [sel0, sel1] = this.selection(size);
  this.cols = [];
  for (let i = 0; i < count; i++) {
    const t = starts[i];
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
        bar.style.height = Math.max(2, Math.round((n / max) * barRoom)) + "px";
        col.appendChild(bar);
      }
    }
    if (sel0 !== null && t >= sel0 && t <= sel1) col.classList.add("sel");
    if (i % step === 0) {
      // the first and the last labels align inward so the canvas never
      // overflows sideways (8.20)
      const edge = i === 0 ? " start" : i + step >= count ? " end" : "";
      // the first day label carries its month, so even a short axis is dated
      const text = i === 0 && size === DAY ? (multiYear ? fmtDayYear(date) : fmtDay(date)) : axisLabel(date, size, multiYear, i === 0);
      col.appendChild(el("span", "x" + edge, text));
    }
    this.root.appendChild(col);
    this.cols.push(col);
  }

  unclutter(this.root.querySelectorAll(".tl-col .x"));

  // an axis with no submissions still shows the sentence, centered (§9)
  if (!d.buckets.length) {
    this.root.appendChild(el("div", "tl-empty", "No submissions in this range"));
  }
  // the canvas is named by what it draws, and each drawn column by its
  // tooltip's words, so a screen reader gets the numbers (9.7, round 1's F13)
  const shownIds = new Set();
  for (const b of d.buckets) for (const id of b.ids || []) shownIds.add(id);
  const span = starts.length ? bucketLabel(new Date(starts[0]), bucket, multiYear) + " to " + bucketLabel(new Date(starts[starts.length - 1]), bucket, multiYear) : "";
  this.root.setAttribute("aria-label", `Submissions by ${bucket}: ${shownIds.size} ${shownIds.size === 1 ? "submission" : "submissions"}${span ? " from " + span : ""}${d.dropped > 0 ? `, ${d.dropped} older not shown` : ""}`);
  for (const col of this.cols) {
    const b = byT.get(Number(col.dataset.t));
    if (!b) continue;
    col.setAttribute("role", "img");
    col.setAttribute("aria-label", this.tipText(b, Number(col.dataset.t), bucket, multiYear));
  }
  // what not even month columns could fit is said, not hidden (9.4)
  if (d.dropped > 0) {
    this.root.appendChild(el("div", "tl-note", `${d.dropped} older ${d.dropped === 1 ? "report" : "reports"} not shown`));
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
Timeline.prototype.selection = function () {
  const from = Number(this.param("from")) || 0;
  const to = Number(this.param("to")) || 0;
  if (!from || !to || to <= from) return [null, null];
  return [this.alignT(from), this.alignT(to - 1)];
};

// alignT is the start of the drawn bucket that holds t (the first one
// for anything earlier); stepT the start dir buckets away; endT the end
// of the bucket starting at t. All three read the walked starts, so
// months, whose widths vary, behave like the fixed sizes.
Timeline.prototype.alignT = function (t) {
  const starts = this.starts || [];
  let r = starts.length ? starts[0] : (this.data ? this.data.from : t);
  for (const s of starts) { if (s <= t) r = s; else break; }
  return r;
};
Timeline.prototype.stepT = function (t, dir) {
  return nextT(t, this.data ? this.data.bucket : "day", dir);
};
Timeline.prototype.endT = function (t) {
  return nextT(t, this.data ? this.data.bucket : "day", 1);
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
  const f = this.multiYear() ? fmtDayYear : fmtDay;
  const label = sameDay(a, b) ? f(a) : f(a) + " – " + f(b);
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

// select sets a selection made on the canvas (§7.2: a click selects that
// bucket, a drag a range, the arrows move or extend it) without changing
// what the canvas draws: the view is pinned to what is on screen. Only a
// selection that walks past an edge slides the view along with it.
Timeline.prototype.select = function (from, to) {
  if (!this.view) this.view = this.shown ? { from: this.shown.from, to: this.shown.to } : { from: 0, to: 0 };
  const d = this.data;
  if (d && d.from) {
    const lo = d.from, hi = this.endT(d.to);
    let shift = 0;
    if (from < lo) shift = from - lo;
    else if (to > hi) shift = to - hi;
    if (shift) this.view = { from: d.from + shift, to: d.to + shift };
  }
  this.commit(from, to);
};

Timeline.prototype.clear = function () {
  this.view = null;
  this.kb = null;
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
Timeline.prototype.multiYear = function () {
  const d = this.data;
  return !!(d && d.from && d.to && new Date(d.from).getFullYear() !== new Date(d.to).getFullYear());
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
    if (!col) { this.hideTip(); return; }
    if (this.drag) {
      const a = Math.min(this.drag.from, Number(col.dataset.t));
      const b = Math.max(this.drag.from, Number(col.dataset.t));
      for (const c of this.cols) {
        const t = Number(c.dataset.t);
        c.classList.toggle("sel", t >= a && t <= b);
      }
    }
    // the tooltip appears after 300 ms on a column (design spec §6) and
    // then follows the pointer within it
    this.tipX = e.clientX;
    if (col !== this.tipCol) {
      this.hideTip();
      this.tipCol = col;
      this.tipTimer = setTimeout(() => {
        if (this.tipCol === col) this.showTooltip(col, this.tipX);
      }, TIP_DELAY);
    } else if (!this.tooltip.hidden) {
      this.showTooltip(col, e.clientX);
    }
  });
  this.root.addEventListener("pointerleave", () => {
    this.hideTip();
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
    this.kb = null;
    this.select(a, b + size());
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
    // the wheel changes what the canvas draws, and selects all of it
    this.view = { from: nf, to: nt };
    this.kb = null;
    this.commit(nf, nt);
  }, { passive: false });

  this.root.addEventListener("keydown", (e) => {
    const from = Number(this.param("from")) || 0;
    const to = Number(this.param("to")) || 0;
    if (e.key === "ArrowLeft" || e.key === "ArrowRight") {
      e.preventDefault();
      if (!this.data || !this.data.from) return;
      this.arrow(e.key === "ArrowLeft" ? -1 : 1, e.shiftKey, from, to);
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

// arrow moves the selection one bucket (←/→) or extends it (Shift+←/→,
// design spec §11). The selection keeps an anchor, where it started, and a
// focus, the end the arrows move; Shift moves only the focus, so it can
// grow the selection either way and shrink it back.
Timeline.prototype.arrow = function (dir, extend, from, to) {
  const s = this.bucketSize();
  const align = (t) => this.alignT(t);
  let anchor = null, focus = null;
  if (from && to) {
    const k = this.kb;
    if (k && k.from === from && k.to === to && k.size === s) {
      anchor = k.anchor;
      focus = k.focus;
    } else {
      anchor = align(from);
      focus = align(to - 1);
    }
  }
  if (anchor !== null && extend) {
    focus = this.stepT(focus, dir);
  } else {
    let start;
    if (anchor !== null) start = this.stepT(dir < 0 ? Math.min(anchor, focus) : Math.max(anchor, focus), dir);
    else start = dir < 0 ? this.data.to : this.data.from;
    anchor = focus = start;
  }
  // stop at the bucket holding now, and at the epoch
  const last = align(Date.now());
  anchor = Math.max(0, Math.min(anchor, last));
  focus = Math.max(0, Math.min(focus, last));
  const a = Math.min(anchor, focus), b = this.endT(Math.max(anchor, focus));
  this.kb = { anchor, focus, size: s, from: a, to: b };
  this.select(a, b);
};

// tipText is what a bucket says: its label, its count and the severities;
// the tooltip and the column's accessible name share it
Timeline.prototype.tipText = function (b, t, bucket, multiYear) {
  let text = bucketLabel(new Date(t), bucket, multiYear) + " · ";
  if (!b || !b.total) return text + "no submissions";
  text += `${b.total} ${b.total === 1 ? "submission" : "submissions"}`;
  const parts = [];
  for (const sev of ["critical", "high", "medium", "low", "clean"]) if (b[sev]) parts.push(`${b[sev]} ${sev}`);
  if (parts.length) text += " · " + parts.join(", ");
  return text;
};

Timeline.prototype.hideTip = function () {
  clearTimeout(this.tipTimer);
  this.tipCol = null;
  this.tooltip.hidden = true;
};

Timeline.prototype.showTooltip = function (col, clientX) {
  const t = Number(col.dataset.t);
  const b = (this.data.buckets || []).find((x) => x.t === t);
  const text = this.tipText(b, t, this.data ? this.data.bucket : "day", this.multiYear());
  this.tooltip.textContent = text;
  this.tooltip.hidden = false;
  const cr = this.root.getBoundingClientRect();
  const x = Math.min(cr.width - 8, Math.max(8, clientX - cr.left));
  this.tooltip.style.left = x + "px";
  this.tooltip.style.transform = "translateX(-50%)";
  this.tooltip.style.top = "6px";
};

// ---- small date helpers, all in the browser's own zone ----
function labelStep(count, width, size) {
  // at most ~14 labels, fewer on a narrow canvas, so they never overlap;
  // a week or month label ("Sep 14", "Oct 2021") needs more room than a
  // day number
  const room = size >= WEEK ? 60 : 32;
  const most = Math.max(1, Math.min(14, Math.floor((width || 0) / room) || 14));
  return Math.max(1, Math.ceil(count / most));
}
// unclutter hides an axis label that would touch the one before it (a
// dated first label is wider than a day number); the last label, the
// newest, always stays and the one it would touch goes instead.
function unclutter(labels) {
  let prev = null;
  const list = Array.from(labels);
  list.forEach((x, i) => {
    const r = x.getBoundingClientRect();
    if (prev && r.left < prev.r.right + 4) {
      if (i === list.length - 1) prev.x.hidden = true;
      else { x.hidden = true; return; }
    }
    prev = { x, r };
  });
}
// isMonthStart: the bucket holds the first of a month (the stronger tick);
// for month columns the stronger tick is January
function isMonthStart(date, size) {
  if (size === MONTH) return date.getMonth() === 0;
  if (size === WEEK) {
    const last = new Date(date.getTime() + 6 * DAY);
    return date.getDate() === 1 || last.getMonth() !== date.getMonth();
  }
  if (size === HOUR) return date.getHours() === 0 && date.getDate() === 1;
  return date.getDate() === 1;
}
// axisLabel: on a multi-year axis the first label and every January carry
// the year (9.4); month columns read "Oct 2021", then "Nov", "Dec", "Jan 2022"
function axisLabel(date, size, multiYear, first) {
  if (size === MONTH) return first || date.getMonth() === 0 ? fmtMonthYear(date) : fmtMonth(date);
  if (size === WEEK) {
    const jan = date.getMonth() === 0 && date.getDate() <= 7;
    return multiYear && (first || jan) ? fmtDayYear(date) : fmtDay(date);
  }
  if (size === HOUR) return date.getHours() === 0 ? fmtDay(date) : String(date.getHours());
  if (date.getDate() === 1) return multiYear && date.getMonth() === 0 ? fmtMonthYear(date) : fmtMonth(date);
  return String(date.getDate());
}
// bucketLabel names one bucket in the tooltip and the selected line
function bucketLabel(date, bucket, multiYear) {
  if (bucket === "month") return fmtMonthYear(date);
  if (bucket === "week") return "Week of " + (multiYear ? fmtDayYear(date) : fmtDay(date));
  if (bucket === "hour") return fmtHour(date);
  return multiYear ? fmtDayYear(date) : fmtDay(date);
}
// dates are English and 24-hour everywhere in the UI, whatever the
// browser's locale (round 1 saw Arabic month names in Firefox)
const LOCALE = "en-US";
function fmtDay(d) {
  return d.toLocaleString(LOCALE, { month: "short", day: "numeric" });
}
function fmtDayYear(d) {
  return d.toLocaleString(LOCALE, { month: "short", day: "numeric", year: "numeric" });
}
function fmtMonth(d) {
  return d.toLocaleString(LOCALE, { month: "short" });
}
function fmtMonthYear(d) {
  return d.toLocaleString(LOCALE, { month: "short", year: "numeric" });
}
function fmtHour(d) {
  return d.toLocaleString(LOCALE, { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit", hour12: false });
}
function sameDay(a, b) {
  return a.getFullYear() === b.getFullYear() && a.getMonth() === b.getMonth() && a.getDate() === b.getDate();
}

// start it — after the prototype is fully defined above
const canvas = document.querySelector("[data-timeline]");
if (canvas) new Timeline(canvas);
