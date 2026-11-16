// mappings.js — the Mappings page (task 13.1): a click on a version with
// no mapping, or a row's "Upload for", puts it in the version field, and
// choosing a file whose name carries a known version picks that one. The
// form works without it; the server guesses the same way from the name.

import "./time.js";

const form = document.querySelector("[data-mapping-form]");
const input = form?.querySelector("#mapping-version");

const pick = (version, focusFile) => {
  if (!input) return;
  input.value = version;
  for (const b of form.querySelectorAll(".mapping-unmapped [data-pick-version]")) {
    b.setAttribute("aria-pressed", String(b.dataset.pickVersion === version));
  }
  if (focusFile) {
    form.scrollIntoView({ block: "nearest" });
    form.querySelector("#mapping-file")?.focus({ preventScroll: true });
  }
};

document.addEventListener("click", (e) => {
  const b = e.target.closest("[data-pick-version]");
  if (b) pick(b.dataset.pickVersion, !b.closest(".mapping-unmapped"));
});

input?.addEventListener("input", () => pick(input.value, false));

// the longest known version the file's name carries, one with no mapping
// first: "mapping-5.24.7.40.txt" → 5.24.7.40
form?.querySelector("#mapping-file")?.addEventListener("change", (e) => {
  const name = e.target.files?.[0]?.name || "";
  const free = (form.dataset.versions || "").split(",").filter(Boolean);
  const known = [...form.querySelectorAll("#mapping-versions option")].map((o) => o.value);
  const best = (list) => list.filter((v) => name.includes(v)).sort((a, b) => b.length - a.length)[0];
  const v = best(free) || best(known);
  if (v) pick(v, false);
});
