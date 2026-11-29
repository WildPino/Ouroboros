// Versions of removed backups (docs/WIREFRAMES.md 4).

import { api, onEvent, BridgeError } from "./bridge.js";
import { text } from "./strings.js";
import { bar, el, formatBytes, formatCount, formatDate, show } from "./ui.js";
import { fieldError } from "./editor.js";

let progress = null;
onEvent("delete", (e) => {
  if (progress) {
    progress(e);
  }
});

// showRemoved lists the removed backups that still have versions; back
// returns to the main window.
export async function showRemoved(root, top, back) {
  show(root, top(), el("h2", {}, text.removedTitle), el("p", { class: "muted" }, text.loading));
  let jobs;
  try {
    jobs = (await api.removedJobs()).jobs;
  } catch (e) {
    show(root, top(), el("h2", {}, text.removedTitle), el("p", { class: "error" }, `${text.error}: ${e.message}`), backButton(back));
    return;
  }
  const list = el("ul", { class: "list" });
  for (const j of jobs) {
    const del = el("button", { type: "button", class: "small" }, text.deleteDots);
    del.addEventListener("click", () => showDelete(root, top, j.name, () => showRemoved(root, top, back)));
    list.append(el("li", {}, el("strong", { class: "name" }, j.name), el("span", { class: "muted" }, text.removedLine(formatCount(j.versions), formatDate(j.newest))), del));
  }
  show(root, top(), el("h2", {}, text.removedTitle), jobs.length ? list : el("p", { class: "muted" }, text.noRemoved), el("p", { class: "muted" }, text.removedHint), backButton(back));
}

function backButton(back) {
  const b = el("button", { type: "button" }, text.back);
  b.addEventListener("click", back);
  return el("div", { class: "buttons" }, b);
}

function showDelete(root, top, name, back) {
  const s = { preview: null, typed: "", errors: {}, message: "", busy: false, phase: null, done: null };

  function render() {
    const parts = [el("h1", {}, text.deleteTitle(name))];
    if (s.done) {
      const close = el("button", { type: "button", class: "primary" }, text.close);
      close.addEventListener("click", back);
      const n = formatCount(s.done.deleted);
      parts.push(el("p", {}, s.done.freedBytes > 0 ? text.deleted(n, formatBytes(s.done.freedBytes)) : text.deletedNoSpace(n)));
      if (s.done.pinnedKept) {
        parts.push(el("p", { class: "muted" }, text.pinnedKept(s.done.pinnedKept)));
      }
      parts.push(el("div", { class: "buttons" }, close));
      show(root, ...parts);
      return;
    }
    if (!s.preview) {
      parts.push(el("p", { class: s.message ? "error" : "muted" }, s.message || text.loading));
      if (s.message) {
        parts.push(backButton(back));
      }
      show(root, ...parts);
      return;
    }
    const p = s.preview;
    parts.push(el("p", {}, text.deleteWhat(formatCount(p.versions), formatBytes(p.freedBytes))));
    if (p.pinned) {
      parts.push(el("p", {}, text.pinnedKept(p.pinned)));
    }
    parts.push(el("p", { class: "warning-text" }, text.cannotUndo));
    const typed = el("input", { id: "confirm-name", value: s.typed, autocomplete: "off", spellcheck: "false", disabled: s.busy });
    const del = el("button", { type: "button", class: "danger", disabled: s.busy || s.typed !== name }, text.delete);
    typed.addEventListener("input", () => {
      s.typed = typed.value;
      del.disabled = s.busy || s.typed !== name;
    });
    del.addEventListener("click", run);
    const cancel = el("button", { type: "button", disabled: s.busy }, text.cancel);
    cancel.addEventListener("click", back);
    parts.push(el("div", { class: "form" }, el("label", { for: "confirm-name" }, text.typeName), typed), fieldError(s.errors, "confirm"));
    if (s.busy && s.phase) {
      const f = s.phase.total ? s.phase.forgotten / s.phase.total : 0;
      parts.push(el("p", {}, s.phase.phase === "prune" ? text.freeingSpace : text.deletingVersions(formatCount(s.phase.forgotten), formatCount(s.phase.total))), bar(f));
    } else if (s.busy) {
      parts.push(el("p", { class: "muted" }, text.waitingConfirmation));
    }
    if (s.message) {
      parts.push(el("p", { class: "error", role: "alert" }, s.message));
    }
    parts.push(el("div", { class: "buttons" }, cancel, del));
    show(root, ...parts);
  }

  async function run() {
    s.busy = true;
    s.message = "";
    s.errors = {};
    s.phase = null;
    progress = (e) => {
      s.phase = e;
      render();
    };
    render();
    try {
      s.done = await api.deleteJob(name, s.typed);
    } catch (e) {
      if (e instanceof BridgeError && e.code === "validation") {
        s.errors = { ...e.fields };
      } else if (e instanceof BridgeError && e.code === "locked") {
        s.message = text.backupRunning;
      } else if (!(e instanceof BridgeError && e.code === "cancelled")) {
        s.message = e.message;
      }
    } finally {
      progress = null;
      s.busy = false;
    }
    render();
  }

  render();
  api.deletePreview(name).then(
    (p) => {
      s.preview = p;
      render();
    },
    (e) => {
      s.message = e.message;
      render();
    },
  );
}
