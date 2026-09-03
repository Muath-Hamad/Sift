// submissions.js — the home page: the upload section toggle, the
// segmented timeline controls that feed the filter form, inline confirm
// rows, and local time rendering. No framework; htmx does the fetching.

const $ = (s, r = document) => r.querySelector(s);
const $$ = (s, r = document) => Array.from(r.querySelectorAll(s));

// ---- upload section ----
const upload = $("#upload");
const toggle = $("[data-upload-toggle]");
const setOpen = (open) => {
  if (!upload) return;
  upload.hidden = !open;
  toggle?.setAttribute("aria-pressed", String(open));
  if (open) upload.querySelector("input[type=file]")?.focus({ preventScroll: true });
};
document.addEventListener("click", (e) => {
  if (e.target.closest("[data-upload-toggle]")) setOpen(upload.hidden);
  if (e.target.closest("[data-upload-close]")) setOpen(false);
});

// ---- the segmented controls write a hidden input and let htmx submit ----
const filters = $("#filters");
filters?.addEventListener("click", (e) => {
  const b = e.target.closest("button[data-set]");
  if (!b) return;
  const input = filters.querySelector(`input[name="${b.dataset.set}"]`);
  if (!input || input.value === b.value) return;
  input.value = b.value;
  for (const o of b.parentElement.querySelectorAll("button[data-set]")) o.setAttribute("aria-pressed", String(o === b));
  if (b.dataset.set === "range") {
    // a preset replaces any custom window
    for (const k of ["from", "to"]) filters.querySelector(`input[name="${k}"]`)?.remove();
  }
  input.dispatchEvent(new Event("change", { bubbles: true }));
});

// ---- rows: confirm rows and local times, on every swap ----
document.addEventListener("click", (e) => {
  const keep = e.target.closest("[data-row-dismiss]");
  if (keep) keep.closest("tr")?.remove();
});

function localize(root) {
  for (const t of $$("time[data-local]", root)) {
    const ms = Number(t.dateTime);
    if (!ms) continue;
    const d = new Date(ms);
    t.textContent = d.toLocaleString(undefined, { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit", hour12: false });
    t.title = d.toString();
  }
}
localize(document);
document.body.addEventListener("htmx:afterSwap", (e) => localize(e.target));

// a re-fetched list keeps the count in the filter bar current
document.body.addEventListener("htmx:afterSwap", (e) => {
  const c = e.target.querySelector?.("[data-count]");
  const target = $("#list-count");
  if (c && target) target.textContent = c.textContent;
});
