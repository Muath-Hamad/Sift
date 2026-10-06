// submissions.js — the home page: the upload section toggle, the
// segmented timeline controls that feed the filter form, inline confirm
// rows, and rows that open their submission. Local times are time.js's.
// No framework; htmx does the fetching.

import "./time.js";
const $ = (s, r = document) => r.querySelector(s);

// ---- upload section ----
const upload = $("#upload");
const toggle = $("[data-upload-toggle]");
const setOpen = (open) => {
  if (!upload) return;
  upload.hidden = !open;
  toggle?.setAttribute("aria-pressed", String(open));
  if (open) upload.querySelector("input[type=file]")?.focus({ preventScroll: true });
};
// ---- the import from MinIO (11.14) ----
const imp = $("#import");
const setImport = (open) => {
  if (!imp) return;
  imp.hidden = !open;
  $("[data-import-toggle]")?.setAttribute("aria-pressed", String(open));
  if (open) imp.querySelector(".import-quick button")?.focus({ preventScroll: true });
};
document.addEventListener("click", (e) => {
  if (e.target.closest("[data-upload-toggle]")) setOpen(upload.hidden);
  if (e.target.closest("[data-upload-close]")) setOpen(false);
  if (e.target.closest("[data-import-toggle]")) setImport(imp.hidden);
  if (e.target.closest("[data-import-close]")) setImport(false);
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

// ---- rows: confirm rows ----
// Keep removes the confirm row, which held the focus; focus goes back to
// the Delete button of the row that asked (9.7, round 1's F12), and only
// falls to the list when that row is gone.
document.addEventListener("click", (e) => {
  const keep = e.target.closest("[data-row-dismiss]");
  if (!keep) return;
  const confirm = keep.closest("tr");
  const row = confirm?.previousElementSibling;
  confirm?.remove();
  const back = row?.querySelector('.row-actions button[aria-label="Delete"]') || $("#submissions-list");
  back?.focus({ preventScroll: true });
});

// ---- a whole row opens its submission (§7.2, task 8.22) ----
// The Device cell's link stays the keyboard's way in; a click anywhere
// else on the row that is not a control, and not the end of a text
// selection, follows it.
document.addEventListener("click", (e) => {
  const row = e.target.closest("#submissions-list tr[data-href]");
  if (!row || e.button !== 0 || e.target.closest("a, button, input, select, label, [data-confirm]")) return;
  if (String(window.getSelection?.() ?? "") !== "") return;
  if (e.ctrlKey || e.metaKey) window.open(row.dataset.href, "_blank", "noopener");
  else location.assign(row.dataset.href);
});

// a re-fetched list keeps the count in the filter bar current
document.body.addEventListener("htmx:afterSwap", (e) => {
  const c = e.target.querySelector?.("[data-count]");
  const target = $("#list-count");
  if (c && target) target.textContent = c.textContent;
});

// ---- on a phone the headers are a row of sort pills (12.4) ----
// A drawn list starts that row at its left end; bring the sorted column's
// pill into view, so the reader sees what the list is sorted by.
const showSorted = () => {
  const th = $("#submissions-list thead th[aria-sort]");
  const row = th?.parentElement;
  if (!row || row.scrollWidth <= row.clientWidth) return;
  const pill = th.getBoundingClientRect();
  const box = row.getBoundingClientRect();
  if (pill.left < box.left || pill.right > box.right) row.scrollLeft += pill.left - box.left - (box.width - pill.width) / 2;
};
showSorted();
document.body.addEventListener("htmx:afterSettle", showSorted);
