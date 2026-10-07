// sort.js — a table whose rows are all on the page sorts in the browser
// (task 12.4). Its header buttons sort it by their column: the first click
// most to least (a text column A to Z), the next click the other way, and
// a click on another column starts that one its own first way. The sorted
// header carries aria-sort, which also draws its arrow. The paged lists
// sort on the server; their headers are htmx and this module leaves them
// alone.
//
// A table htmx draws again (the Rules pane after an edit) gets back the
// sort it had. A row htmx swaps in place (a rule switched off) stays where
// it is, so the row under the pointer does not jump away from it.

// how the cells of a column type rank; a text column compares as text
const RANK = {
  sev: { critical: 4, high: 3, medium: 2, low: 1, "by level": 0.5, clean: 0 },
  lvl: { F: 5, E: 4, W: 3, I: 2, D: 1, V: 0 },
  bool: { true: 1, yes: 1, false: 0, no: 0 },
};

// what each way puts first, for the header's title: [descending, ascending]
const WORDS = {
  num: ["most first", "fewest first"],
  text: ["Z to A", "A to Z"],
  sev: ["worst first", "mildest first"],
  lvl: ["worst first", "mildest first"],
  ver: ["newest first", "oldest first"],
  bool: ["yes first", "no first"],
};

const collator = new Intl.Collator(undefined, { sensitivity: "base", numeric: true });

// the sort each table had, by its data-sort-table name
const kept = new Map();

// cell is what a row's cell in column i says; data-sort-value overrides
// the text where the text does not rank (a switch, say)
function cell(row, i) {
  const td = row.cells[i];
  if (!td) return "";
  return (td.dataset.sortValue ?? td.textContent).replace(/\s+/g, " ").trim();
}

// key turns a cell into what compare orders; null is a value the row does
// not have ("—", "unknown", nothing), which sorts last both ways
function key(type, s) {
  if (s === "" || s === "—" || s === "unknown" || s === "none") return null;
  switch (type) {
    case "num": {
      const n = Number(s.replace(/[,\s]/g, ""));
      return Number.isFinite(n) ? n : null;
    }
    case "sev":
    case "lvl":
    case "bool":
      return RANK[type][s] ?? null;
    case "ver": {
      // "Android 13", "iOS 17.2", "5.24.7.40": the words, then the numbers
      const at = s.search(/\d/);
      if (at < 0) return { word: s.toLowerCase(), parts: [] };
      return { word: s.slice(0, at).trim().toLowerCase(), parts: s.slice(at).match(/\d+/g).map(Number) };
    }
  }
  return s;
}

function compare(type, a, b) {
  if (type === "text") return collator.compare(a, b);
  if (type === "ver") {
    if (a.word !== b.word) return collator.compare(a.word, b.word);
    for (let i = 0; i < Math.max(a.parts.length, b.parts.length); i++) {
      const d = (a.parts[i] ?? -1) - (b.parts[i] ?? -1);
      if (d) return d;
    }
    return 0;
  }
  return a - b;
}

// groups are the rows that move together: a row and the ones under it
// (a metric's steps, a delete question)
function groups(tbody) {
  const out = [];
  for (const tr of tbody.rows) {
    const child = tr.classList.contains("sub") || tr.classList.contains("split");
    if (child && out.length) out[out.length - 1].rows.push(tr);
    else out.push({ rows: [tr], i: out.length });
  }
  return out;
}

function headers(table) {
  return [...(table.tHead?.rows[0]?.cells ?? [])];
}

// sortTable sorts table by column col, ascending or not. Rows that tie
// keep the order they had.
function sortTable(table, col, asc) {
  const th = headers(table)[col];
  const btn = th?.querySelector("button[data-sort]");
  if (!btn) return;
  const type = btn.dataset.sort;
  for (const tbody of table.tBodies) {
    const gs = groups(tbody);
    for (const g of gs) g.k = key(type, cell(g.rows[0], col));
    gs.sort((a, b) => {
      if (a.k === null || b.k === null) {
        if (a.k === b.k) return a.i - b.i;
        return a.k === null ? 1 : -1;
      }
      const d = compare(type, a.k, b.k);
      return d ? (asc ? d : -d) : a.i - b.i;
    });
    tbody.append(...gs.flatMap((g) => g.rows));
  }
  for (const other of headers(table)) if (other !== th) other.removeAttribute("aria-sort");
  th.setAttribute("aria-sort", asc ? "ascending" : "descending");
  titles(table);
  if (table.dataset.sortTable) kept.set(table.dataset.sortTable, { col, asc });
}

// titles say on each header how its column is sorted and what a click does
function titles(table) {
  for (const th of headers(table)) {
    const btn = th.querySelector("button[data-sort]");
    if (!btn) continue;
    const [down, up] = WORDS[btn.dataset.sort] ?? WORDS.text;
    const now = th.getAttribute("aria-sort");
    if (now === "descending") btn.title = `Sorted ${down}. Click for ${up}.`;
    else if (now === "ascending") btn.title = `Sorted ${up}. Click for ${down}.`;
    else btn.title = `Sort ${btn.dataset.first === "asc" ? up : down}`;
  }
}

document.addEventListener("click", (e) => {
  const btn = e.target.closest?.("button.th-sort[data-sort]");
  const th = btn?.closest("th");
  const table = th?.closest("table[data-sort-table]");
  if (!table) return;
  const now = th.getAttribute("aria-sort");
  const asc = now ? now === "descending" : btn.dataset.first === "asc";
  sortTable(table, th.cellIndex, asc);
});

// init gives the tables under root their titles, and a table drawn again
// the sort it had
function init(root) {
  if (!root?.querySelectorAll) return;
  const tables = root.matches("table[data-sort-table]") ? [root] : root.querySelectorAll("table[data-sort-table]");
  for (const table of tables) {
    const k = kept.get(table.dataset.sortTable);
    if (k) sortTable(table, k.col, k.asc);
    else titles(table);
  }
}

init(document.documentElement);
document.addEventListener("htmx:load", (e) => init(e.detail?.elt));
