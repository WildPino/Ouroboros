// The first setup (docs/WIREFRAMES.md 1): three questions, then the steps
// of setup.run and the first backup.

import { api, onEvent, BridgeError } from "./bridge.js";
import { text } from "./strings.js";
import { el, formatBytes, formatCount, isWithin, samePath } from "./ui.js";

const STEPS = [
  ["install", text.stepInstall],
  ["storage", text.stepStorage],
  ["schedule", text.stepSchedule],
  ["backup", text.stepBackup],
];

export function startSetup(root, finished) {
  const s = {
    drives: [],
    drive: null,
    repository: "",
    folders: [],
    profile: "",
    ownAccount: false,
    errors: {},
    steps: {},
    stepErrors: {},
    storageDone: false,
    poll: 0,
  };

  onEvent("setup", (e) => {
    s.steps[e.step] = e.state;
    if (e.step === "storage" && e.state === "done") {
      s.storageDone = true;
    }
    if (e.error) {
      s.stepErrors[e.step] = e.error.message;
    } else {
      delete s.stepErrors[e.step];
    }
    if (s.screen === 4) {
      showProgress();
    }
  });
  // Later backups, started from the main window, are not the setup's.
  onEvent("backup", () => {
    if (s.over) {
      return;
    }
    clearInterval(s.poll);
    if (!s.stepErrors.backup) {
      s.over = true;
      finished();
    }
  });

  function page(step, title, hint, body, buttons) {
    const parts = [
      el("div", { class: "header" }, el("h1", {}, text.title), step ? el("span", { class: "muted" }, text.stepOf(step)) : null),
      el("h2", {}, title),
      hint ? el("p", { class: "muted" }, hint) : null,
      ...body,
      el("div", { class: "buttons" }, ...buttons),
    ];
    root.replaceChildren(...parts.filter((p) => p !== null));
  }

  function fieldError(name) {
    return s.errors[name] ? el("p", { class: "error", role: "alert" }, s.errors[name]) : null;
  }

  // 1.1 Where to keep the backups.
  async function showWhere() {
    s.screen = 1;
    if (s.drives.length === 0) {
      try {
        s.drives = (await api.drives()).drives;
      } catch (e) {
        s.errors.repository = e.message;
      }
      s.drive = pickDefaultDrive(s.drives);
      if (s.drive) {
        s.repository = `${s.drive.letter}\\Ouroboros`;
      }
    }
    const list = el("div", { class: "choices", role: "radiogroup" });
    for (const d of s.drives) {
      const input = el("input", { type: "radio", name: "drive", checked: d === s.drive });
      input.addEventListener("change", () => {
        s.drive = d;
        s.repository = `${d.letter}\\Ouroboros`;
        delete s.errors.repository;
        showWhere();
      });
      list.append(
        el("label", { class: "choice" },
          input,
          el("span", { class: "letter" }, d.letter),
          el("span", { class: "label" }, d.label),
          el("span", { class: "muted" }, text.freeOf(formatBytes(d.free), formatBytes(d.size))),
        ),
      );
      if (d.system) {
        list.append(el("p", { class: "warning" }, text.systemDrive));
      }
      if (d.removable) {
        list.append(el("p", { class: "muted indent" }, text.removableDrive));
      }
    }
    if (s.drives.length === 0) {
      list.append(el("p", { class: "error" }, text.noDrives));
    }
    const change = el("button", { type: "button", disabled: !s.drive }, text.change);
    change.addEventListener("click", async () => {
      const r = await api.pickFolder(`${s.drive.letter}\\`);
      if (r.path) {
        s.repository = r.path;
        s.drive = s.drives.find((d) => samePath(d.letter, r.path.slice(0, 2))) || s.drive;
        delete s.errors.repository;
        showWhere();
      }
    });
    const next = el("button", { type: "button", class: "primary", disabled: !s.drive }, text.next);
    next.addEventListener("click", () => {
      // The folders are checked again against the backup folder chosen
      // now; a problem found with the previous one no longer applies.
      delete s.errors.sources;
      showWhat();
    });
    page(1, text.whereTitle, text.whereHint, [
      list,
      el("div", { class: "folder" },
        el("span", {}, text.folder),
        el("input", { type: "text", readonly: true, value: s.repository, "aria-label": text.folder }),
        change,
      ),
      fieldError("repository"),
    ], [next]);
  }

  // 1.2 What to back up.
  async function showWhat() {
    s.screen = 2;
    if (s.folders.length === 0 && !s.profile) {
      try {
        const r = await api.suggestedFolders();
        s.profile = r.profile;
        s.ownAccount = r.ownAccount;
        s.folders = r.folders.map((f) => ({ name: f.name, path: f.path, checked: true, added: false }));
      } catch (e) {
        s.errors.sources = e.message;
      }
    }
    const list = el("div", { class: "choices" });
    for (const f of s.folders) {
      const box = el("input", { type: "checkbox", checked: f.checked });
      box.addEventListener("change", () => {
        f.checked = box.checked;
        delete s.errors.sources;
        showWhat();
      });
      const row = el("label", { class: "choice" }, box, el("span", { class: "label" }, f.name), el("span", { class: "muted path" }, f.path));
      if (f.added) {
        const rm = el("button", { type: "button", class: "small" }, text.remove);
        rm.addEventListener("click", (e) => {
          e.preventDefault();
          s.folders = s.folders.filter((x) => x !== f);
          showWhat();
        });
        row.append(rm);
      }
      list.append(row);
    }
    const add = el("button", { type: "button" }, text.addFolder);
    add.addEventListener("click", async () => {
      const r = await api.pickFolder(s.profile);
      if (!r.path) {
        return;
      }
      const problem = folderProblem(r.path);
      if (problem) {
        s.errors.sources = problem;
      } else {
        const name = r.path.split("\\").filter(Boolean).pop() || r.path;
        s.folders.push({ name, path: r.path, checked: true, added: true });
        delete s.errors.sources;
      }
      showWhat();
    });
    const back = el("button", { type: "button" }, text.back);
    back.addEventListener("click", () => showWhere());
    const next = el("button", { type: "button", class: "primary" }, text.next);
    next.addEventListener("click", () => {
      const ticked = s.folders.filter((f) => f.checked);
      if (ticked.length === 0) {
        s.errors.sources = text.needOneFolder;
        showWhat();
        return;
      }
      for (const f of ticked) {
        const problem = folderProblem(f.path, f);
        if (problem) {
          s.errors.sources = `${f.path}: ${problem}`;
          showWhat();
          return;
        }
      }
      showPassword();
    });
    page(2, text.whatTitle, s.ownAccount ? text.ownAccount : "", [
      list,
      el("p", {}, add),
      fieldError("sources"),
      el("p", { class: "muted" }, text.every6Hours),
    ], [back, next]);
  }

  function folderProblem(path, self) {
    if (s.folders.some((f) => f !== self && samePath(f.path, path))) {
      return text.alreadyListed;
    }
    if (isWithin(path, s.repository)) {
      return text.insideBackup;
    }
    if (isWithin(s.repository, path)) {
      return text.containsBackup;
    }
    return "";
  }

  // 1.3 Password.
  function showPassword() {
    s.screen = 3;
    const pw = el("input", { type: "password", autocomplete: "new-password", id: "pw1" });
    const again = el("input", { type: "password", autocomplete: "new-password", id: "pw2" });
    const box = el("input", { type: "checkbox", id: "written" });
    const problemSlot = el("div", {}, fieldError("password"));
    // A refused attempt keeps what was typed, so one wrong letter in the
    // repetition does not mean typing both passwords again; the message
    // goes as soon as either is changed.
    const clearProblem = () => {
      delete s.errors.password;
      problemSlot.replaceChildren();
    };
    for (const input of [pw, again, box]) {
      input.addEventListener("input", clearProblem);
    }
    const back = el("button", { type: "button" }, text.back);
    back.addEventListener("click", () => {
      pw.value = again.value = "";
      delete s.errors.password;
      showWhat();
    });
    const start = el("button", { type: "button", class: "primary" }, text.start);
    start.addEventListener("click", () => {
      const problem = passwordProblem(pw.value, again.value, box.checked);
      if (problem) {
        s.errors.password = problem;
        problemSlot.replaceChildren(fieldError("password"));
        const field = problem === text.tickWrittenDown ? box : problem === text.passwordsDiffer ? again : pw;
        field.focus();
        if (field !== box) {
          field.select();
        }
        return;
      }
      const password = pw.value;
      pw.value = again.value = "";
      delete s.errors.password;
      run(password);
    });
    page(3, text.passwordTitle, text.passwordHint, [
      el("div", { class: "form" },
        el("label", { for: "pw1" }, text.password), pw,
        el("label", { for: "pw2" }, text.repeatPassword), again,
      ),
      el("label", { class: "choice" }, box, el("span", {}, text.writtenDown)),
      problemSlot,
    ], [back, start]);
    pw.focus();
  }

  function sources() {
    return s.folders.filter((f) => f.checked).map((f) => f.path);
  }

  // run calls setup.run; password is undefined once the storage exists.
  async function run(password) {
    s.stepErrors = {};
    showProgress();
    try {
      await api.setup(s.repository, sources(), password);
      startPolling();
    } catch (e) {
      if (e instanceof BridgeError && e.code === "validation") {
        s.errors = { ...e.fields };
        if (s.errors.repository) {
          showWhere();
        } else if (s.errors.sources) {
          showWhat();
        } else {
          showPassword();
        }
        return;
      }
      const failed = STEPS.find(([id]) => s.steps[id] === "running" || s.steps[id] === "failed");
      if (failed) {
        s.steps[failed[0]] = "failed";
        s.stepErrors[failed[0]] = e.message;
      } else {
        s.stepErrors.install = e.message;
        s.steps.install = "failed";
      }
      showProgress();
    }
  }

  function startPolling() {
    clearInterval(s.poll);
    const tick = async () => {
      try {
        const st = await api.status(false);
        s.progress = st.running ? st.progress : null;
        if (s.screen === 4) {
          showProgress();
        }
      } catch {
        // The next tick tries again.
      }
    };
    tick();
    s.poll = setInterval(tick, 2000);
  }

  // 1.4 Setting up and first backup.
  function showProgress() {
    s.screen = 4;
    const list = el("ul", { class: "steps" });
    let failedStep = "";
    for (const [id, label] of STEPS) {
      const state = s.steps[id] || "";
      const mark = state === "done" ? `[${text.done}]` : state === "failed" ? `[${text.failed}]` : state === "running" ? "[....]" : "[    ]";
      const item = el("li", { class: state }, el("span", { class: "mark" }, mark), el("span", {}, label));
      if (state === "failed") {
        failedStep = id;
        item.append(el("p", { class: "error" }, s.stepErrors[id] || ""));
      }
      if (id === "backup" && state === "running" && s.progress && s.progress.backup) {
        const b = s.progress.backup;
        const pct = Math.round((b.percent_done || 0) * 100);
        // The content security policy refuses style attributes, not
        // styles set through the DOM.
        const fill = el("div");
        fill.style.width = `${pct}%`;
        item.append(
          el("div", { class: "bar", role: "progressbar", "aria-valuenow": pct, "aria-valuemin": 0, "aria-valuemax": 100 }, fill),
          el("p", { class: "muted" }, `${pct}% · ${text.filesOf(formatCount(b.files_done), formatCount(b.total_files))}, ${text.bytesOf(formatBytes(b.bytes_done), formatBytes(b.total_bytes))}`),
        );
      }
      list.append(item);
    }
    const buttons = [];
    if (failedStep) {
      const again = el("button", { type: "button", class: "primary" }, text.tryAgain);
      again.addEventListener("click", () => {
        if (s.storageDone) {
          run(undefined);
        } else {
          showPassword();
        }
      });
      buttons.push(again);
    }
    page(0, text.settingUp, "", [list, s.steps.backup === "running" ? el("p", {}, text.canClose) : null], buttons);
  }

  showWhere();
}

// pickDefaultDrive prefers a fixed drive other than Windows' with the most
// free space, then a removable one, then the Windows drive.
function pickDefaultDrive(drives) {
  const by = (list) => list.sort((a, b) => b.free - a.free)[0];
  return by(drives.filter((d) => !d.system && !d.removable)) ||
    by(drives.filter((d) => !d.system)) ||
    drives[0] || null;
}

function passwordProblem(pw, again, written) {
  if (pw.length < 8) {
    return text.passwordShort;
  }
  if (pw.trim() !== pw) {
    return text.passwordSpaces;
  }
  if (pw !== again) {
    return text.passwordsDiffer;
  }
  if (!written) {
    return text.tickWrittenDown;
  }
  return "";
}
