// The main window (docs/WIREFRAMES.md 2, 5, 6, 7 and 7.1): the backups and
// their state, restore, the program settings, uninstall and update.

import { api, onEvent, BridgeError } from "./bridge.js";
import { text } from "./strings.js";
import { bar, el, formatBytes, formatCount, formatDate, formatWhen, show } from "./ui.js";
import { showEditor } from "./editor.js";
import { showRemoved } from "./removed.js";
import { showRestore as drawRestore } from "./restore.js";
import { showSettings as drawSettings } from "./settings.js";

// Quick refresh while the window is visible (DESIGN.md §12.8, question 8).
const REFRESH_MS = 5000;
// Problems shown before "Show all".
const RECENT_SHOWN = 3;

export function startMain(root, info) {
  const s = {
    info,
    view: "backups",
    status: null,
    // Snapshot counts come only from a full refresh; quick ones keep them.
    snapshots: null,
    jobSnapshots: {},
    // Removed backups that still have versions, from a full refresh.
    removed: [],
    error: "",
    message: "",
    busy: false,
    loading: false,
    wasRunning: false,
    timer: 0,
  };

  onEvent("backup", (e) => {
    if (e && e.error && e.error.code !== "cancelled") {
      s.message = text.backupFailed(e.job, e.error.message);
    }
    refresh(true);
  });

  document.addEventListener("visibilitychange", () => {
    if (!document.hidden) {
      refresh(false);
    }
  });

  function successes(st) {
    return (st.jobs || []).map((j) => `${j.name}=${j.last_success}`).join(",");
  }

  async function refresh(withSnapshots) {
    if (s.loading && !withSnapshots) {
      return;
    }
    s.loading = true;
    try {
      const st = await api.status(withSnapshots);
      if (st.snapshots) {
        s.snapshots = st.snapshots;
        s.jobSnapshots = {};
        for (const j of st.jobs || []) {
          if (j.snapshots !== null && j.snapshots !== undefined) {
            s.jobSnapshots[j.name] = j.snapshots;
          }
        }
      }
      // A backup that ended between two quick refreshes is seen only by
      // its new last success; the version counts then need a full one.
      const ended = (s.wasRunning && !st.running) || (s.status !== null && successes(s.status) !== successes(st));
      s.wasRunning = Boolean(st.running);
      s.status = st;
      s.error = "";
      if (ended && !withSnapshots) {
        refresh(true);
      }
      if (withSnapshots && st.snapshots) {
        api.removedJobs().then(
          (r) => {
            s.removed = r.jobs;
            render();
          },
          () => {
            // The line stays as it was; the next full refresh tries again.
          },
        );
      }
    } catch (e) {
      s.error = e.message;
    } finally {
      s.loading = false;
    }
    render();
  }

  function startTimer() {
    clearInterval(s.timer);
    s.timer = setInterval(() => {
      if (!document.hidden) {
        refresh(false);
      }
    }, REFRESH_MS);
  }

  function render() {
    if (s.view === "backups") {
      showBackups();
    } else if (s.view === "problems") {
      showProblems();
    }
  }

  function topBar() {
    const tab = (id, label) =>
      el(
        "button",
        { type: "button", class: "tab", "aria-current": s.view === id || (id === "backups" && (s.view === "problems" || s.view === "removed")) ? "page" : null },
        label,
      );
    const backups = tab("backups", text.backups);
    const restore = tab("restore", text.restoreTab);
    const settings = tab("settings", text.settings);
    backups.addEventListener("click", () => {
      s.view = "backups";
      showBackups();
    });
    restore.addEventListener("click", showRestore);
    settings.addEventListener("click", showSettings);
    return el("nav", { class: "header" }, el("h1", {}, text.title), el("div", { class: "tabs" }, backups, restore, settings));
  }

  async function act(f) {
    s.busy = true;
    s.message = "";
    render();
    try {
      await f();
    } catch (e) {
      if (!(e instanceof BridgeError && e.code === "cancelled")) {
        s.message = e instanceof BridgeError && e.code === "locked" ? text.backupRunning : e.message;
      }
    } finally {
      s.busy = false;
    }
    await refresh(true);
  }

  // 2. Main window.
  function showBackups() {
    s.view = "backups";
    const st = s.status;
    const parts = [topBar()];
    if (s.message) {
      parts.push(el("p", { class: "error", role: "alert" }, s.message));
    }
    if (!st) {
      parts.push(el("p", { class: s.error ? "error" : "muted" }, s.error ? `${text.error}: ${s.error}` : text.loading));
      show(root, ...parts);
      return;
    }
    if (s.error) {
      parts.push(el("p", { class: "error" }, text.statusStale(s.error)));
    }
    parts.push(automaticLine(st));
    if (st.hold) {
      parts.push(holdBox(st.hold));
    }
    if (st.running) {
      parts.push(el("p", { class: "muted" }, text.backupRunning));
    }
    const add = el("button", { type: "button", class: "small" }, text.addBackup);
    add.addEventListener("click", () => edit(null));
    parts.push(el("div", { class: "line section-head" }, el("h2", {}, text.backups), add));
    const jobs = st.jobs || [];
    if (jobs.length === 0) {
      parts.push(el("p", { class: "muted" }, text.noJobs));
    }
    parts.push(el("div", { class: "cards" }, ...jobs.map((j) => jobCard(st, j))));
    if (s.removed.length > 0) {
      const manage = el("button", { type: "button", class: "small" }, text.manage);
      manage.addEventListener("click", () => {
        s.view = "removed";
        showRemoved(root, topBar, back);
      });
      parts.push(el("div", { class: "line" }, el("span", { class: "muted" }, text.removedCount(s.removed.length, formatCount(s.removed.reduce((n, r) => n + r.versions, 0)))), manage));
    }
    parts.push(...driveSection(st));
    parts.push(...problemsSection(st));
    show(root, ...parts);
  }

  // The deletion hold after an unusual backup (DESIGN.md §3.10).
  function holdBox(h) {
    const restore = el("button", { type: "button" }, text.holdRestore);
    restore.addEventListener("click", showRestore);
    const release = el("button", { type: "button", disabled: s.busy }, text.holdRelease);
    release.addEventListener("click", () => act(api.releaseHold));
    const added = formatBytes(h.added_bytes);
    const typical = formatBytes(h.typical_bytes);
    return el(
      "section",
      { class: "hold", role: "alert" },
      el("h2", {}, text.holdTitle(h.job)),
      el("p", {}, h.snapshot_id ? text.holdAdded(added, typical) : text.holdFilled(added, typical)),
      el("p", {}, text.holdAdvice(formatWhen(h.since))),
      el("div", { class: "buttons" }, restore, release),
    );
  }

  function automaticLine(st) {
    const t = st.task || {};
    let state = text.unknown;
    let button = null;
    if (t.installed === false) {
      state = text.notScheduled;
    } else if (t.paused === true) {
      state = text.pausedState;
      button = el("button", { type: "button", disabled: s.busy }, text.resume);
      button.addEventListener("click", () => act(api.resume));
    } else if (t.paused === false) {
      state = text.on;
      button = el("button", { type: "button", disabled: s.busy }, text.pause);
      button.addEventListener("click", () => act(api.pause));
    }
    return el(
      "div",
      { class: "line" },
      el("span", { class: t.paused || t.installed === false ? "warning-text" : null }, `${text.automatic} ${state}`),
      button,
    );
  }

  function jobResult(st, j) {
    const p = st.running ? st.progress : null;
    if (p && p.job === j.name) {
      return { kind: "running" };
    }
    if (!j.last_attempt && !j.last_success) {
      return { kind: "never", label: text.notYetRun };
    }
    if (j.failed) {
      return { kind: "failed", label: text.failedAt(formatWhen(j.last_attempt)), detail: j.last_error };
    }
    if (j.last_backup_warnings > 0) {
      return { kind: "warn", label: text.okWithWarnings(formatWhen(j.last_success)), detail: text.filesNotRead(j.last_backup_warnings) };
    }
    return { kind: "ok", label: text.okAt(formatWhen(j.last_success)) };
  }

  function jobCard(st, j) {
    const r = jobResult(st, j);
    const paths = j.paths || [];
    const head = el("div", { class: "card-line" }, el("strong", { class: "name" }, j.name));
    if (r.kind === "running") {
      const b = st.progress.backup;
      const fraction = b ? b.percent_done : 0;
      head.append(el("span", {}, text.runningState), bar(fraction), el("span", { class: "muted" }, b ? `${Math.floor(fraction * 100)}%` : text.preparing));
    } else {
      head.append(el("span", { class: `result ${r.kind}` }, r.label));
      head.append(el("span", { class: "muted next" }, nextLine(st, j)));
    }
    const versions = s.jobSnapshots[j.name];
    const info = el(
      "div",
      { class: "card-line muted" },
      el("span", { class: "name", title: paths.join("\n") }, paths.length === 1 ? paths[0] : text.folders(paths.length)),
      versions === undefined ? null : el("span", {}, text.versions(formatCount(versions))),
    );
    const now = el("button", { type: "button", disabled: s.busy || st.running ? true : null, title: st.running ? text.backupRunning : null }, text.backUpNow);
    now.addEventListener("click", () => act(() => api.backupNow(j.name)));
    return el(
      "section",
      { class: "card" },
      el("div", {}, head, info, r.detail ? el("p", { class: r.kind === "failed" ? "error" : "warning-text" }, r.detail) : null),
      el("div", { class: "card-actions" }, now, editButton(j.name)),
    );
  }

  function editButton(name) {
    const b = el("button", { type: "button" }, text.edit);
    b.addEventListener("click", () => edit(name));
    return b;
  }

  // back returns to the backups and reads everything again, since the
  // screen left may have changed the configuration or the storage.
  function back() {
    s.view = "backups";
    showBackups();
    refresh(true);
  }

  // edit opens the editor on the job named name, or on a new one.
  async function edit(name) {
    s.view = "editor";
    show(root, el("p", { class: "muted" }, text.loading));
    let cfg;
    try {
      cfg = await api.config();
    } catch (e) {
      s.message = e.message;
      back();
      return;
    }
    const job = name === null ? null : cfg.jobs.find((j) => j.name === name);
    if (name !== null && !job) {
      back();
      return;
    }
    showEditor(root, cfg, job, { done: back, back: () => { s.view = "backups"; showBackups(); } });
  }

  function nextLine(st, j) {
    const t = st.task || {};
    if (t.installed === false || t.paused === true) {
      return "";
    }
    if (j.due) {
      return text.nextSoon;
    }
    return j.next_run ? text.nextRun(formatWhen(j.next_run)) : "";
  }

  function driveSection(st) {
    const repo = st.repository || {};
    const out = [el("h2", {}, text.backupDrive(driveOf(repo.path)))];
    const p = st.partition;
    if (p && p.total_bytes > 0) {
      const used = (p.total_bytes - p.free_bytes) / p.total_bytes;
      out.push(el("div", { class: "line" }, bar(used), el("span", { class: "muted" }, text.usedPercent(Math.round(used * 100)))));
      out.push(
        el(
          "p",
          { class: "facts" },
          repo.size_bytes !== null && repo.size_bytes !== undefined ? el("span", {}, text.backupsSize(formatBytes(repo.size_bytes))) : null,
          el("span", {}, text.freeSize(formatBytes(p.free_bytes))),
          el("span", {}, text.keptFree(formatBytes(p.min_free_bytes))),
        ),
      );
    } else if (!(st.problems || []).length) {
      // Otherwise the problems below say why, as "the backup drive D: is
      // not connected" does.
      out.push(el("p", { class: "muted" }, text.driveUnknown));
    }
    if (s.snapshots) {
      out.push(el("p", {}, s.snapshots.oldest ? text.oldest(formatDate(s.snapshots.oldest)) : text.noVersions));
    }
    for (const problem of st.problems || []) {
      out.push(el("p", { class: "warning-text" }, problem));
    }
    return out;
  }

  function problemsSection(st) {
    const recent = st.recent_problems || [];
    const all = el("button", { type: "button", class: "small" }, text.showAll);
    all.addEventListener("click", () => {
      s.view = "problems";
      showProblems();
    });
    const out = [el("div", { class: "line section-head" }, el("h2", {}, text.recentProblems), recent.length > RECENT_SHOWN ? all : null)];
    if (recent.length === 0) {
      out.push(el("p", { class: "muted" }, text.noProblems));
    } else {
      out.push(problemList(recent.slice(0, RECENT_SHOWN)));
    }
    return out;
  }

  function showProblems() {
    const recent = (s.status && s.status.recent_problems) || [];
    const back = el("button", { type: "button" }, text.back);
    back.addEventListener("click", showBackups);
    show(root, topBar(), el("h2", {}, text.recentProblems), problemList(recent), el("div", { class: "buttons" }, back));
  }

  // 6. Restore, from the backups configured and the removed ones that
  // still have versions.
  function showRestore() {
    s.view = "restore";
    const jobs = ((s.status && s.status.jobs) || []).map((j) => j.name);
    for (const r of s.removed) {
      if (!jobs.includes(r.name)) {
        jobs.push(r.name);
      }
    }
    drawRestore(root, topBar, jobs, back);
  }

  // 5. Settings, with the program at the end.
  function showSettings() {
    s.view = "settings";
    const program = () => {
      const uninstall = el("button", { type: "button" }, text.uninstallButton);
      uninstall.addEventListener("click", () => showUninstall(root, s.status, { back: showSettings }));
      return [el("h2", {}, text.program), el("p", {}, text.versionLine(display(s.info.version))), el("div", {}, uninstall)];
    };
    drawSettings(root, topBar, program);
  }

  showBackups();
  refresh(true);
  startTimer();
}

export function problemList(records) {
  return el(
    "ul",
    { class: "problems" },
    ...records.map((r) => el("li", {}, el("span", { class: "mark" }, "!"), el("span", { class: "muted when" }, formatWhen(r.time)), el("span", {}, problemText(r)))),
  );
}

function problemText(r) {
  const what = r.kind === "backup" && r.job ? r.job : text.kinds[r.kind] || r.kind;
  if (r.unusual && !r.error) {
    return `${what}: ${text.unusualRecord}`;
  }
  let detail = r.error;
  if (!detail) {
    detail = r.kind === "backup" ? text.filesNotRead(r.warnings || 0) : text.warnings(r.warnings || 0);
  }
  return `${what}: ${detail}`;
}

function driveOf(path) {
  const m = /^([A-Za-z]:)/.exec(path || "");
  return m ? m[1].toUpperCase() : path || "";
}

function display(v) {
  return String(v || "").replace(/^v/, "");
}

// 7. Uninstall. With back unset, as when opened from "Installed apps",
// "Cancel" closes the window.
export async function showUninstall(root, status, { back } = {}) {
  const s = { removeConfig: false, busy: false, message: "", repository: status && status.repository ? status.repository.path : "" };
  if (!s.repository) {
    try {
      const st = await api.status(false);
      s.repository = st.repository ? st.repository.path : "";
    } catch {
      // The screen says "your backups" without the folder.
    }
  }
  function render() {
    const box = el("input", { type: "checkbox", id: "remove-config", checked: s.removeConfig, disabled: s.busy });
    box.addEventListener("change", () => {
      s.removeConfig = box.checked;
    });
    const cancel = el("button", { type: "button", disabled: s.busy }, text.cancel);
    cancel.addEventListener("click", () => (back ? back() : window.close()));
    const go = el("button", { type: "button", class: "primary", disabled: s.busy }, s.busy ? text.uninstalling : text.uninstall);
    go.addEventListener("click", run);
    show(root, 
      el("h1", {}, text.uninstallTitle),
      el("p", {}, text.uninstallStops),
      el("p", {}, s.repository ? text.uninstallKeeps(s.repository) : text.uninstallKeepsUnknown),
      el("p", {}, box, " ", el("label", { for: "remove-config" }, text.removeConfig)),
      el("div", { class: "buttons" }, cancel, go),
      s.message ? el("p", { class: "error", role: "alert" }, s.message) : null,
    );
  }
  async function run() {
    s.busy = true;
    s.message = "";
    render();
    try {
      const r = await api.uninstall(s.removeConfig);
      finished(root, text.uninstalled, r, null);
      return;
    } catch (e) {
      if (!(e instanceof BridgeError && e.code === "cancelled")) {
        s.message = e.message;
      }
    }
    s.busy = false;
    render();
  }
  render();
}

// 7.1 Update.
export function showUpdate(root, info, openMain) {
  const s = { busy: false, message: "" };
  function render() {
    const close = el("button", { type: "button", disabled: s.busy }, text.close);
    close.addEventListener("click", () => window.close());
    const go = el("button", { type: "button", class: "primary", disabled: s.busy }, s.busy ? text.updating : text.update);
    go.addEventListener("click", run);
    show(root, 
      el("h1", {}, text.updateTitle),
      el("p", {}, text.updateVersions(display(info.installedVersion), display(info.version))),
      el("p", {}, text.updateKeeps),
      el("div", { class: "buttons" }, close, go),
      s.message ? el("p", { class: "error", role: "alert" }, s.message) : null,
    );
  }
  async function run() {
    s.busy = true;
    s.message = "";
    render();
    try {
      const r = await api.update();
      finished(root, text.updated(display(info.version)), r, openMain);
      return;
    } catch (e) {
      s.message = e.message;
    }
    s.busy = false;
    render();
  }
  render();
}

// finished shows the end of an update or uninstall: what happened, the
// notes, and "Close" or, with next, a button that goes on.
function finished(root, title, r, next) {
  const button = el("button", { type: "button", class: "primary" }, next ? text.openOuroboros : text.close);
  button.addEventListener("click", () => (next ? next() : window.close()));
  show(root, 
    el("h1", {}, title),
    r.restartNeeded ? el("p", {}, text.restartNeeded) : null,
    ...(r.notes || []).map((n) => el("p", { class: "muted" }, n)),
    el("div", { class: "buttons" }, button),
  );
}
