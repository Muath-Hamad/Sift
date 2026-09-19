// time.js — one way to show a moment, on every page (task 8.22).
//
// The server renders <time datetime="<epoch ms>" data-local> in UTC
// ("Sep 18 14:02 UTC"); this module rewrites it in the browser's own
// zone, 24-hour, with English month names and ASCII digits whatever the
// browser's locale — "Sep 18 14:02". The title carries the full moment
// with its offset. It runs on load and again on every htmx swap, and the
// pages that build rows themselves call localize() on what they built.

const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];
const pad = (n) => String(n).padStart(2, "0");

// offset is minutes east of UTC as "UTC+3" or "UTC−4:30".
function offset(d) {
  let min = -d.getTimezoneOffset();
  const sign = min < 0 ? "−" : "+";
  min = Math.abs(min);
  return "UTC" + sign + Math.floor(min / 60) + (min % 60 ? ":" + pad(min % 60) : "");
}

// formatLocal is "Sep 18 14:02" in the browser's zone.
export function formatLocal(ms) {
  const d = new Date(ms);
  return `${MONTHS[d.getMonth()]} ${d.getDate()} ${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

// formatFull is the hover title: "2026-09-18 14:02:07 (UTC+3)".
export function formatFull(ms) {
  const d = new Date(ms);
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())} (${offset(d)})`;
}

// localize rewrites every <time data-local> under root.
export function localize(root = document) {
  const list = root.matches?.("time[data-local]") ? [root] : [];
  for (const t of list.concat(Array.from(root.querySelectorAll?.("time[data-local]") ?? []))) {
    const ms = Number(t.getAttribute("datetime"));
    if (!ms) continue;
    t.textContent = formatLocal(ms);
    t.title = formatFull(ms);
    t.dataset.localized = "1";
  }
}

localize(document);
// an outerHTML swap retires its target, so the whole page is re-read; it
// holds a few dozen <time> elements at most
document.addEventListener("htmx:afterSwap", () => localize(document));
