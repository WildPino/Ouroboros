// The backup editor (docs/WIREFRAMES.md 3).

import { api, BridgeError } from "./bridge.js";
import { text } from "./strings.js";
import { el, isWithin, samePath, show } from "./ui.js";

// handEditedBox is the warning shown before rewriting a configuration file
// edited outside Ouroboros; "Save anyway" calls again with the overwrite.
export function handEditedBox(message, onSave, onCancel) {
  const save = el("button", { type: "button", class: "primary" }, text.saveAnyway);
  save.addEventListener("click", onSave);
  const cancel = el("button", { type: "button" }, text.cancel);
  cancel.addEventListener("click", onCancel);
  return el("div", { class: "notice", role: "alert" }, el("p", {}, message), el("div", { class: "buttons" }, cancel, save));
}

// fieldError shows the error of one field under it.
export function fieldError(errors, name) {
  return errors[name] ? el("p", { class: "error", role: "alert" }, errors[name]) : null;
}

// showEditor edits job, or a new backup when job is null. config is the
// result of config.get; done is called after a save or a removal, back on
// "Cancel".
export function showEditor(root, config, job, { done, back }) {
  const isNew = job === null;
  const s = {
    name: isNew ? "" : job.name,
    paths: isNew ? [] : [...job.paths],
    exclude: isNew ? [] : [...job.exclude],
    pattern: "",
    interval: isNew ? "6h" : job.interval,
    vss: isNew ? true : job.vss,
    errors: {},
    message: "",
    handEdited: "",
    pendingSave: null,
    removing: false,
    busy: false,
  };
  const intervals = [...config.intervals];
  if (!intervals.includes(s.interval)) {
    intervals.push(s.interval);
  }

  function folderProblem(p) {
    if (s.paths.some((q) => samePath(q, p))) {
      return text.alreadyListed;
    }
    if (isWithin(p, config.repository)) {
      return text.insideBackup;
    }
    if (isWithin(config.repository, p)) {
      return text.containsBackup;
    }
    return "";
  }

  function render() {
    const name = isNew
      ? el("input", { id: "job-name", value: s.name, maxlength: 64, autocomplete: "off", spellcheck: "false", disabled: s.busy })
      : el("strong", { id: "job-name" }, s.name);
    if (isNew) {
      name.addEventListener("input", () => {
        s.name = name.value;
      });
    }

    const folders = el("ul", { class: "list" });
    for (const p of s.paths) {
      const remove = el("button", { type: "button", class: "small", disabled: s.busy }, text.remove);
      remove.addEventListener("click", () => {
        s.paths = s.paths.filter((q) => q !== p);
        render();
      });
      folders.append(el("li", {}, el("span", { class: "path" }, p), remove));
    }
    const add = el("button", { type: "button", disabled: s.busy }, text.addFolder);
    add.addEventListener("click", async () => {
      let r;
      try {
        r = await api.pickFolder("");
      } catch (e) {
        s.errors.paths = e.message;
        render();
        return;
      }
      if (!r.path) {
        return;
      }
      const problem = folderProblem(r.path);
      if (problem) {
        s.errors.paths = problem;
      } else {
        s.paths.push(r.path);
        delete s.errors.paths;
      }
      render();
    });

    const patterns = el("ul", { class: "list" });
    for (const p of s.exclude) {
      const remove = el("button", { type: "button", class: "small", disabled: s.busy }, text.remove);
      remove.addEventListener("click", () => {
        s.exclude = s.exclude.filter((q) => q !== p);
        render();
      });
      patterns.append(el("li", {}, el("span", { class: "path" }, p), remove));
    }
    const pattern = el("input", { id: "pattern", value: s.pattern, maxlength: 1024, autocomplete: "off", spellcheck: "false", disabled: s.busy });
    pattern.addEventListener("input", () => {
      s.pattern = pattern.value;
    });
    const addPattern = el("button", { type: "button", disabled: s.busy }, text.add);
    const onAdd = () => {
      const p = s.pattern.trim();
      if (!p) {
        return;
      }
      if (s.exclude.some((q) => q.toLowerCase() === p.toLowerCase())) {
        s.errors.exclude = text.patternListed;
      } else {
        s.exclude.push(p);
        s.pattern = "";
        delete s.errors.exclude;
      }
      render();
      document.getElementById("pattern").focus();
    };
    addPattern.addEventListener("click", onAdd);
    pattern.addEventListener("keydown", (e) => {
      if (e.key === "Enter") {
        e.preventDefault();
        onAdd();
      }
    });

    const interval = el("select", { id: "interval", disabled: s.busy });
    for (const i of intervals) {
      interval.append(el("option", { value: i, selected: i === s.interval }, text.intervalName(i)));
    }
    interval.addEventListener("change", () => {
      s.interval = interval.value;
    });
    const vss = el("input", { type: "checkbox", id: "vss", checked: s.vss, disabled: s.busy });
    vss.addEventListener("change", () => {
      s.vss = vss.checked;
    });

    const cancel = el("button", { type: "button", disabled: s.busy }, text.cancel);
    cancel.addEventListener("click", back);
    const save = el("button", { type: "button", class: "primary", disabled: s.busy }, text.save);
    save.addEventListener("click", () => saveJob(false));
    let remove = null;
    if (!isNew) {
      remove = el("button", { type: "button", class: "danger", disabled: s.busy }, text.removeBackup);
      remove.addEventListener("click", () => {
        s.removing = true;
        s.message = "";
        render();
      });
    }

    let notice = null;
    if (s.handEdited) {
      notice = handEditedBox(
        s.handEdited,
        () => s.pendingSave(true),
        () => {
          s.handEdited = "";
          render();
        },
      );
    } else if (s.removing) {
      const yes = el("button", { type: "button", class: "danger", disabled: s.busy }, text.removeBackupYes);
      yes.addEventListener("click", () => removeJob(false));
      const no = el("button", { type: "button", disabled: s.busy }, text.cancel);
      no.addEventListener("click", () => {
        s.removing = false;
        render();
      });
      notice = el("div", { class: "notice", role: "alert" }, el("p", {}, text.removeQuestion(s.name)), el("div", { class: "buttons" }, no, yes));
    }

    show(
      root,
      el("h1", {}, isNew ? text.addBackupTitle : text.editBackupTitle),
      el("div", { class: "form" }, el("label", { for: "job-name" }, text.name), name),
      isNew ? el("p", { class: "muted" }, text.nameHint) : null,
      fieldError(s.errors, "name"),
      el("h2", {}, text.foldersTitle),
      folders,
      el("div", {}, add),
      fieldError(s.errors, "paths"),
      el("h2", {}, text.skipTitle),
      patterns,
      el("div", { class: "line" }, pattern, addPattern),
      el("p", { class: "muted" }, text.skipHint),
      fieldError(s.errors, "exclude"),
      el("div", { class: "form" }, el("label", { for: "interval" }, text.backUpEvery), interval),
      fieldError(s.errors, "interval"),
      el("p", {}, vss, " ", el("label", { for: "vss" }, text.openFiles)),
      s.message ? el("p", { class: "error", role: "alert" }, s.message) : null,
      notice,
      notice ? null : el("div", { class: "buttons" }, remove ? el("span", { class: "left" }, remove) : null, cancel, save),
    );
  }

  async function run(f, retry) {
    s.busy = true;
    s.message = "";
    render();
    try {
      await f();
      done();
      return;
    } catch (e) {
      s.busy = false;
      if (e instanceof BridgeError && e.code === "hand_edited") {
        s.handEdited = e.message;
        s.pendingSave = retry;
      } else if (e instanceof BridgeError && e.code === "validation") {
        s.errors = { ...e.fields };
        s.handEdited = "";
        s.message = Object.keys(e.fields).length ? "" : e.message;
      } else if (e instanceof BridgeError && e.code === "cancelled") {
        s.handEdited = "";
      } else {
        s.handEdited = "";
        s.message = e.message;
      }
    }
    render();
  }

  function saveJob(overwrite) {
    s.removing = false;
    s.errors = {};
    const j = { name: s.name.trim(), paths: s.paths, exclude: s.exclude, interval: s.interval, vss: s.vss };
    return run(() => api.saveJob(j, isNew, overwrite), saveJob);
  }

  function removeJob(overwrite) {
    return run(() => api.removeJob(s.name, overwrite), removeJob);
  }

  render();
}
