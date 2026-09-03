// analysis.js — the filter bar on /analysis (6.2).
//
// Every filter lives in the query string, so applying one is a plain
// navigation: the URL round-trips the whole page state and the browser's
// own back button restores it, with no history cache to keep in step.
// The form works without this module through its Apply button, which this
// module hides because the design applies a filter the moment it changes.

const form = document.getElementById("analysis-filters");

if (form) {
  form.classList.add("js");
  form.addEventListener("change", () => apply());
  // Enter inside the bar means the same thing as changing a select.
  form.addEventListener("submit", (e) => {
    e.preventDefault();
    apply();
  });
  // A browser restores the values a form had when you left it, which on a
  // back navigation would leave a select showing a filter the URL no
  // longer carries. These controls answer to the URL and nothing else.
  syncFromURL();
  window.addEventListener("pageshow", syncFromURL);
}

function syncFromURL() {
  const params = new URLSearchParams(location.search);
  for (const el of form.elements) {
    if (!el.name) continue;
    if (el.type === "checkbox") {
      el.checked = params.get(el.name) === el.value;
    } else {
      const want = params.get(el.name);
      el.value = want !== null ? want : el.dataset.default || "";
    }
  }
}

function apply() {
  const params = new URLSearchParams(new FormData(form));
  for (const [key, value] of [...params]) {
    if (value === "") params.delete(key);
  }
  const query = params.toString();
  location.assign(form.action + (query ? "?" + query : ""));
}
