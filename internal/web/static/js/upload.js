// upload.js — the dropzone on the submissions page (task 3.2, design spec
// §6 .dropzone, §7.2). Files go up one request each with five in flight,
// so twenty dropped files show twenty rows moving independently and no
// single request grows huge (§5.1). Each answer is the server's
// upload-results fragment; its result cell is adopted into the row, so
// the copy ("Already uploaded on Sep 12 — Open", the rejection sentence)
// is the server's. The page never reloads: the list refreshes itself on
// the submission-updated trigger. Without JavaScript the plain form still
// posts and lands on the submission.

import { localize } from "./time.js";

const form = document.querySelector("#upload");
if (form) {
  const input = form.querySelector('input[type="file"]');
  const zone = form.querySelector(".dropzone");
  const rows = form.querySelector("[data-rows]");
  const status = form.querySelector("#upload-status");
  const csrf = form.querySelector('input[name="_csrf"]')?.value ?? "";
  const PARALLEL = 5;

  // with JavaScript the submit button is not needed: choosing files uploads
  form.querySelector(".upload-actions")?.setAttribute("hidden", "");

  const el = (tag, cls, text) => {
    const e = document.createElement(tag);
    if (cls) e.className = cls;
    if (text !== undefined) e.textContent = text;
    return e;
  };
  const human = (n) => {
    if (n < 1024) return n + " B";
    if (n < 1024 * 1024) return (n / 1024).toFixed(0) + " KB";
    return (n / 1048576).toFixed(1) + " MB";
  };

  const queue = [];
  let active = 0, total = 0, done = 0;

  function say() {
    if (!status) return;
    const pending = total - done;
    status.hidden = pending === 0;
    status.textContent = pending ? `Uploading ${done + 1} of ${total}…` : "";
    if (pending === 0) total = done = 0;
  }

  function add(files) {
    for (const f of files) {
      const row = el("div", "upload-row");
      const bar = el("i");
      const result = el("span", "result", "Waiting…");
      row.append(el("span", "name", f.name), el("span", "size", human(f.size)), el("span", "progress"), result);
      row.querySelector(".progress").appendChild(bar);
      rows.appendChild(row);
      queue.push({ file: f, row, bar, result });
      total++;
    }
    say();
    pump();
  }

  // dropped turns a drop into files; a folder gets a row saying what to
  // upload instead (task 11.7) — a browser uploads files, and a report's
  // folder is what the app's zip unpacks to. Items are read at once: they
  // are gone once the drop event returns.
  function dropped(dt) {
    const folders = new Set();
    for (const it of Array.from(dt?.items || [])) {
      const entry = it.webkitGetAsEntry?.();
      if (entry?.isDirectory) folders.add(entry.name);
    }
    for (const name of folders) {
      refuse(name, "This is a folder. Upload the zip the app made for the report, not the folder unpacked from it, or zip the folder and upload that.");
    }
    return Array.from(dt?.files || []).filter((f) => !folders.has(f.name));
  }

  function refuse(name, sentence) {
    const row = el("div", "upload-row");
    row.append(el("span", "name", name), el("span", "size", "—"), el("span", "progress"), el("span", "result reject", sentence));
    rows.appendChild(row);
  }

  function pump() {
    while (active < PARALLEL && queue.length) send(queue.shift());
  }

  function send(job) {
    active++;
    job.result.textContent = "Uploading…";
    const body = new FormData();
    if (csrf) body.append("_csrf", csrf);
    body.append("files[]", job.file, job.file.name);
    const xhr = new XMLHttpRequest();
    xhr.open("POST", form.action);
    xhr.setRequestHeader("HX-Request", "true");
    xhr.upload.addEventListener("progress", (e) => {
      if (e.lengthComputable) job.bar.style.width = Math.round((e.loaded / e.total) * 100) + "%";
    });
    xhr.addEventListener("loadend", () => {
      job.bar.style.width = "100%";
      settle(job, xhr);
      active--;
      done++;
      say();
      pump();
      // one refresh after the whole batch settles, not one per file: a
      // per-file trigger races the list's own outerHTML swap and the
      // later triggers are lost across it.
      if (active === 0 && queue.length === 0) window.htmx?.trigger(document.body, "submission-updated");
    });
    xhr.send(body);
  }

  // settle adopts the server's result cell into the row; an error reply
  // is one sentence, shown as a rejection.
  function settle(job, xhr) {
    const type = xhr.getResponseHeader("Content-Type") || "";
    if (xhr.status >= 200 && xhr.status < 300 && type.includes("text/html")) {
      const doc = new DOMParser().parseFromString(xhr.responseText, "text/html");
      const cell = doc.querySelector(".upload-row .result");
      if (cell) {
        job.result.className = cell.className;
        job.result.replaceChildren(...Array.from(cell.childNodes, (n) => document.importNode(n, true)));
        localize(job.result); // "Already uploaded on Sep 12 14:02", in this browser's zone
        return;
      }
    }
    job.result.className = "result reject";
    job.result.textContent = xhr.status === 0
      ? "The upload did not reach the server."
      : (xhr.responseText || "").replace(/<[^>]+>/g, "").trim().slice(0, 200) || `The server answered ${xhr.status}.`;
  }

  // ---- inputs: the file picker, the dropzone, the form ----
  input.addEventListener("change", () => {
    if (input.files?.length) add(Array.from(input.files));
    input.value = "";
  });
  zone.querySelector(".choose")?.addEventListener("click", (e) => { e.preventDefault(); input.click(); });
  form.addEventListener("submit", (e) => e.preventDefault());
  for (const ev of ["dragenter", "dragover"]) zone.addEventListener(ev, (e) => { e.preventDefault(); zone.classList.add("over"); });
  for (const ev of ["dragleave", "dragend"]) zone.addEventListener(ev, () => zone.classList.remove("over"));
  zone.addEventListener("drop", (e) => {
    e.preventDefault();
    zone.classList.remove("over");
    const files = dropped(e.dataTransfer);
    if (files.length) add(files);
  });
  // dropping anywhere on the page opens the section and takes the files
  document.addEventListener("dragover", (e) => { if (e.dataTransfer?.types?.includes("Files")) e.preventDefault(); });
  document.addEventListener("drop", (e) => {
    if (!e.dataTransfer?.files?.length || zone.contains(e.target)) return;
    e.preventDefault();
    form.hidden = false;
    document.querySelector("[data-upload-toggle]")?.setAttribute("aria-pressed", "true");
    const files = dropped(e.dataTransfer);
    if (files.length) add(files);
  });
}
