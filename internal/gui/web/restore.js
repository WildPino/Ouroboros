// Restore (docs/WIREFRAMES.md 6): choose a version, choose files, restore.

import { api, onEvent, BridgeError } from "./bridge.js";
import { text } from "./strings.js";
import { bar, el, formatBytes, formatCount, formatWhen, isWithin, samePath, setBar, show } from "./ui.js";

let progress = null;
onEvent("restore", (e) => {
  if (progress) {
    progress(e);
  }
});

function parentOf(folder) {
  if (folder.length <= 3) {
    return "";
  }
  const i = folder.lastIndexOf("\\");
  return i <= 2 ? folder.slice(0, 3) : folder.slice(0, i);
}

// crumbs splits C:\Users\me into C:\, C:\Users and C:\Users\me.
function crumbs(folder) {
  if (!folder) {
    return [];
  }
  const out = [{ name: folder.slice(0, 2), path: folder.slice(0, 3) }];
  let path = folder.slice(0, 2);
  for (const part of folder.slice(3).split("\\").filter(Boolean)) {
    path = `${path}\\${part}`;
    out.push({ name: part, path });
  }
  return out;
}

// showRestore starts at the choice of a version. jobs are the names to
// restore from; done returns to the main window.
export function showRestore(root, top, jobs, done) {
  const s = {
    job: jobs[0] || "",
    snapshots: null,
    snapshot: null,
    folder: "",
    entries: null,
    selected: new Map(),
    mode: "new",
    target: "",
    confirming: false,
    error: "",
    busy: false,
    progress: null,
    result: null,
    stopped: false,
  };

  // 6.1 Choose a version.
  async function loadSnapshots() {
    s.snapshots = null;
    s.snapshot = null;
    s.error = "";
    renderVersions();
    if (!s.job) {
      return;
    }
    try {
      const r = await api.snapshots(s.job);
      s.snapshots = [...r.snapshots].reverse();
    } catch (e) {
      s.error = e.message;
      s.snapshots = [];
    }
    renderVersions();
  }

  function renderVersions() {
    const pick = el("select", { id: "job" });
    for (const j of jobs) {
      pick.append(el("option", { value: j, selected: j === s.job }, j));
    }
    pick.addEventListener("change", () => {
      s.job = pick.value;
      loadSnapshots();
    });
    const list = el("div", { class: "versions", role: "listbox" });
    for (const sn of s.snapshots || []) {
      const row = el(
        "button",
        { type: "button", class: "version", role: "option", "aria-selected": s.snapshot === sn ? "true" : "false" },
        el("span", {}, formatWhen(sn.time)),
        el("span", { class: "muted" }, sn.pinned ? text.pinned : ""),
        el("span", { class: "muted" }, sn.size_bytes === null || sn.size_bytes === undefined ? "" : formatBytes(sn.size_bytes)),
      );
      row.addEventListener("click", () => {
        s.snapshot = sn;
        renderVersions();
      });
      row.addEventListener("dblclick", () => {
        s.snapshot = sn;
        openSnapshot();
      });
      list.append(row);
    }
    const open = el("button", { type: "button", class: "primary", disabled: !s.snapshot }, text.open);
    open.addEventListener("click", openSnapshot);
    let state = null;
    if (!s.job) {
      state = el("p", { class: "muted" }, text.noJobs);
    } else if (s.snapshots === null) {
      state = el("p", { class: "muted" }, text.loading);
    } else if (s.error) {
      state = el("p", { class: "error" }, `${text.error}: ${s.error}`);
    } else if (s.snapshots.length === 0) {
      state = el("p", { class: "muted" }, text.noVersions);
    }
    show(
      root,
      top(),
      el("div", { class: "form" }, el("label", { for: "job" }, text.restoreFrom), pick),
      state,
      list,
      el("div", { class: "buttons" }, open),
    );
  }

  function openSnapshot() {
    if (!s.snapshot) {
      return;
    }
    s.selected = new Map();
    s.mode = "new";
    s.target = "";
    const paths = s.snapshot.paths || [];
    browse(paths.length === 1 ? paths[0] : "");
  }

  // 6.2 Choose files.
  async function browse(folder) {
    s.folder = folder;
    s.entries = null;
    s.error = "";
    renderFiles();
    try {
      const r = await api.listFolder(s.snapshot.id, folder);
      s.folder = r.folder;
      s.entries = r.entries;
    } catch (e) {
      s.error = e.message;
      s.entries = [];
    }
    renderFiles();
  }

  function coveredBy(path) {
    for (const p of s.selected.keys()) {
      if (!samePath(p, path) && isWithin(path, p)) {
        return p;
      }
    }
    return "";
  }

  function toggle(entry, on) {
    s.error = "";
    if (on) {
      for (const p of [...s.selected.keys()]) {
        if (isWithin(p, entry.path)) {
          s.selected.delete(p);
        }
      }
      s.selected.set(entry.path, entry.type);
    } else {
      s.selected.delete(entry.path);
    }
    renderFiles();
  }

  function summary() {
    let folders = 0;
    let files = 0;
    for (const t of s.selected.values()) {
      if (t === "dir") {
        folders++;
      } else {
        files++;
      }
    }
    return text.selectedCount(folders, files);
  }

  function renderFiles() {
    const other = el("button", { type: "button", class: "small", disabled: s.busy }, text.otherVersion);
    other.addEventListener("click", () => {
      s.error = "";
      renderVersions();
    });
    const path = el("nav", { class: "crumbs" });
    const all = el("button", { type: "button", class: "link" }, text.allDrives);
    all.addEventListener("click", () => browse(""));
    path.append(all);
    for (const c of crumbs(s.folder)) {
      const b = el("button", { type: "button", class: "link" }, c.name);
      b.addEventListener("click", () => browse(c.path));
      path.append(" > ", b);
    }

    const rows = el("ul", { class: "entries" });
    if (s.folder) {
      const up = el("button", { type: "button", class: "link" }, "..");
      up.addEventListener("click", () => browse(parentOf(s.folder)));
      rows.append(el("li", {}, el("span", { class: "check" }), up));
    }
    for (const e of s.entries || []) {
      const cover = coveredBy(e.path);
      const isRoot = e.path.length <= 3;
      const box = el("input", {
        type: "checkbox",
        checked: Boolean(cover) || s.selected.has(e.path),
        disabled: Boolean(cover) || isRoot || s.busy,
        "aria-label": e.name,
      });
      box.addEventListener("change", () => toggle(e, box.checked));
      let name;
      if (e.type === "dir") {
        name = el("button", { type: "button", class: "link" }, e.name);
        name.addEventListener("click", () => browse(e.path));
      } else {
        name = el("span", {}, e.name);
      }
      rows.append(
        el(
          "li",
          {},
          el("span", { class: "check" }, box),
          el("span", { class: "entry-name" }, name),
          el("span", { class: "muted" }, e.type === "dir" ? text.folderType : e.size_bytes === null ? "" : formatBytes(e.size_bytes)),
          el("span", { class: "muted" }, e.type === "dir" || !e.modified ? "" : formatWhen(e.modified)),
        ),
      );
    }

    const newBox = el("input", { type: "radio", name: "mode", id: "mode-new", checked: s.mode === "new", disabled: s.busy });
    newBox.addEventListener("change", () => {
      s.mode = "new";
      s.confirming = false;
      s.error = "";
      renderFiles();
    });
    const origBox = el("input", { type: "radio", name: "mode", id: "mode-original", checked: s.mode === "original", disabled: s.busy });
    origBox.addEventListener("change", () => {
      s.mode = "original";
      s.error = "";
      renderFiles();
    });
    const change = el("button", { type: "button", class: "small", disabled: s.busy || s.mode !== "new" }, text.change);
    change.addEventListener("click", async () => {
      s.error = "";
      try {
        const r = await api.pickFolder(s.target);
        if (r.path) {
          s.target = r.path;
        }
      } catch (e) {
        s.error = e.message;
      }
      renderFiles();
    });

    const restore = el("button", { type: "button", class: "primary", disabled: s.busy || s.selected.size === 0 }, text.restore);
    restore.addEventListener("click", () => {
      if (s.mode === "original") {
        s.confirming = true;
        renderFiles();
      } else {
        run();
      }
    });
    let confirm = null;
    if (s.confirming && s.mode === "original") {
      const yes = el("button", { type: "button", class: "danger" }, text.continue);
      yes.addEventListener("click", () => {
        s.confirming = false;
        run();
      });
      const no = el("button", { type: "button" }, text.cancel);
      no.addEventListener("click", () => {
        s.confirming = false;
        renderFiles();
      });
      confirm = el("div", { class: "notice", role: "alert" }, el("p", {}, text.replaceQuestion(formatWhen(s.snapshot.time))), el("div", { class: "buttons" }, no, yes));
    }

    show(
      root,
      el("div", { class: "line" }, el("h2", {}, `${s.job}, ${formatWhen(s.snapshot.time)}`), other),
      path,
      s.entries === null ? el("p", { class: "muted" }, text.loading) : rows,
      s.entries !== null && s.entries.length === 0 && !s.error ? el("p", { class: "muted" }, text.emptyFolder) : null,
      s.error ? el("p", { class: "error", role: "alert" }, s.error) : null,
      el("p", {}, summary()),
      el(
        "div",
        { class: "targets" },
        el("span", {}, text.restoreTo),
        el("div", {}, newBox, " ", el("label", { for: "mode-new" }, s.target ? text.toFolder(s.target) : text.toNewFolder()), " ", change),
        el("span", {}),
        el("div", {}, origBox, " ", el("label", { for: "mode-original" }, text.toOriginal)),
      ),
      confirm,
      confirm ? null : el("div", { class: "buttons" }, restore),
    );
  }

  // 6.3 Restoring. The screen is built once and progress events change only
  // its figures: rebuilt on every event, "Stop" would lose the keyboard
  // focus and be a new element for screen readers each time.
  let updateProgress = null;
  function renderProgress() {
    const meter = bar(0);
    const percent = el("span", {});
    const files = el("span", { class: "muted" });
    const stop = el("button", { type: "button" }, text.stop);
    stop.addEventListener("click", async () => {
      s.stopped = true;
      stop.disabled = true;
      try {
        await api.stopRestore();
      } catch {
        // The restore ends on its own; its result says what happened.
      }
    });
    show(root, el("h1", {}, text.restoring), el("div", { class: "line" }, meter, percent, files), el("div", { class: "buttons" }, stop));
    updateProgress = (p) => {
      setBar(meter, p.percent_done || 0);
      percent.textContent = `${Math.floor((p.percent_done || 0) * 100)}%`;
      files.textContent = p.total_files ? text.filesOf(formatCount(p.files_restored || 0), formatCount(p.total_files)) : text.preparing;
    };
    updateProgress(s.progress || {});
  }

  function renderResult(lines, canOpen) {
    const doneButton = el("button", { type: "button", class: "primary" }, text.finish);
    doneButton.addEventListener("click", done);
    let open = null;
    if (canOpen) {
      open = el("button", { type: "button" }, text.openFolder);
      open.addEventListener("click", () => api.openRestored().catch(() => {}));
    }
    show(root, el("h1", {}, text.restoreTitle), ...lines.map((l) => el("p", {}, l)), el("div", { class: "buttons" }, open, doneButton));
  }

  async function run() {
    s.busy = true;
    s.stopped = false;
    s.progress = null;
    s.error = "";
    progress = (e) => {
      s.progress = e;
      if (updateProgress) {
        updateProgress(e);
      }
    };
    renderProgress();
    const paths = [...s.selected.keys()];
    try {
      const r = await api.restore(s.snapshot.id, paths, s.mode === "new" ? s.target : "", s.mode === "original");
      const n = formatCount(r.total_files);
      renderResult([r.original ? text.restoredOriginal(n) : text.restoredTo(n, r.target)], !r.original);
    } catch (e) {
      if (e instanceof BridgeError && e.code === "cancelled" && s.stopped) {
        renderResult([text.restoreStopped(formatCount((s.progress && s.progress.files_restored) || 0))], s.mode === "new");
      } else {
        s.error = "";
        if (e instanceof BridgeError && e.code === "nothing_matched") {
          s.error = text.nothingMatched;
        } else if (!(e instanceof BridgeError && e.code === "cancelled")) {
          s.error = e.message;
        }
        s.busy = false;
        renderFiles();
      }
    } finally {
      progress = null;
      updateProgress = null;
      s.busy = false;
    }
  }

  loadSnapshots();
}
