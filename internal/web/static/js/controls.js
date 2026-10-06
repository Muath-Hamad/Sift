// controls.js — a filter control answers anywhere inside its border
// (task 12.3), on every page: shell.js imports it.
//
//   * A filter pill is a label around a caption, a native <select> and a
//     chevron: "Severity  any ⌄". The select was only as wide as its
//     value, so a click on the caption only focused it, and a click on the
//     padding or the chevron did nothing. The CSS under 12.3 in
//     app-extra.css stretches the select over the whole pill: its padding
//     reaches back under the caption and on under the chevron, and an
//     equal negative margin gives the room back, so the pill keeps its
//     width and the value its place. The one length CSS cannot know is how
//     far the value starts from the pill's edge, which is the caption's
//     width: fit measures it into --pill-lead and marks the pill .fit.
//     Without this script a pill works as it did before.
//   * A search box is a border around a magnifier and a field: a press
//     anywhere in it that is not on one of its buttons puts the caret in
//     the field.
//   * A pill whose filter is set carries the accent as soon as it is set:
//     the submissions list changes its filters in place, without a reload
//     that would mark it.

const PILL = ".select";
const fitted = new WeakSet();

// fit measures where the pill's value starts and stretches its select
// over the pill. A pill that is not rendered (a hidden tab) is measured
// when it shows: the observer below sees its caption appear.
function fit(pill) {
  const sel = pill.querySelector(":scope > select");
  if (!sel || !pill.getClientRects().length) return false;
  const cs = getComputedStyle(pill);
  const caption = pill.querySelector(":scope > .label");
  const edge = pill.getBoundingClientRect().left + pill.clientLeft;
  const lead = caption
    ? caption.getBoundingClientRect().right + (parseFloat(cs.columnGap) || 0) - edge
    : parseFloat(cs.paddingLeft) || 0;
  pill.style.setProperty("--pill-lead", lead.toFixed(3) + "px");
  pill.style.setProperty("--pill-trail", cs.paddingRight);
  pill.classList.add("fit");
  return true;
}

// A caption changes width when it is first shown or its font arrives;
// the observer fires once on observe, too, so it does the first fit.
const watch = typeof ResizeObserver === "function"
  ? new ResizeObserver((entries) => { for (const e of entries) { const p = e.target.closest(PILL); if (p) fit(p); } })
  : null;

function adopt(root) {
  const pills = [...(root.querySelectorAll?.(PILL) ?? [])];
  if (root.matches?.(PILL)) pills.push(root);
  for (const pill of pills) {
    if (fitted.has(pill) || !pill.querySelector(":scope > select")) continue;
    fitted.add(pill);
    if (watch) watch.observe(pill.querySelector(":scope > .label") || pill);
    else fit(pill);
  }
}

// a captioned pill shows whether its filter is set; a select's
// data-default is the value that means "not set" (the analysis range)
function mark(sel) {
  const pill = sel.closest(PILL);
  if (!pill || !pill.querySelector(":scope > .label")) return;
  pill.classList.toggle("is-set", sel.value !== (sel.dataset.default ?? ""));
}

adopt(document);
// what htmx swaps in (the rule editor), and the page its history brings
// back, whose selects show the values they were rendered with
document.addEventListener("htmx:load", (e) => adopt(e.target));
document.addEventListener("htmx:historyRestore", () => {
  adopt(document);
  for (const sel of document.querySelectorAll(PILL + " > select")) mark(sel);
});
document.addEventListener("change", (e) => { if (e.target instanceof HTMLSelectElement) mark(e.target); });

// a press on a search box's magnifier or padding puts the caret in it
document.addEventListener("mousedown", (e) => {
  if (e.button !== 0) return;
  const box = e.target.closest?.(".search");
  if (!box || e.target.closest("input, button, select, textarea, a")) return;
  const field = box.querySelector("input");
  if (!field || field.disabled) return;
  e.preventDefault(); // the press would otherwise take the focus away
  field.focus();
});
