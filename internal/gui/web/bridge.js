// The only way the page reaches Go. Each function sends one call of the
// bridge contract and returns a promise settled by Go's reply; names that
// are not listed here do not exist. Go also sends events, which reach the
// listeners added with onEvent.

const pending = new Map();
const listeners = new Map();
let nextId = 1;

window.chrome.webview.addEventListener("message", (e) => {
  const m = e.data;
  if (m === null || typeof m !== "object") {
    return;
  }
  if (typeof m.id === "number") {
    const p = pending.get(m.id);
    if (p === undefined) {
      return;
    }
    pending.delete(m.id);
    if (m.error) {
      p.reject(new BridgeError(m.error));
    } else {
      p.resolve(m.result);
    }
    return;
  }
  if (typeof m.event === "string") {
    for (const fn of listeners.get(m.event) || []) {
      fn(m.data);
    }
  }
});

export class BridgeError extends Error {
  constructor(e) {
    super(e.message);
    this.code = e.code;
    this.fields = e.fields || {};
  }
}

function call(name, args) {
  const id = nextId++;
  const promise = new Promise((resolve, reject) => {
    pending.set(id, { resolve, reject });
  });
  window.chrome.webview.postMessage(JSON.stringify({ id, call: name, args }));
  return promise;
}

export function onEvent(name, fn) {
  if (!listeners.has(name)) {
    listeners.set(name, []);
  }
  listeners.get(name).push(fn);
}

export const api = Object.freeze({
  appInfo: () => call("app.info"),
  update: () => call("app.update"),
  // Go asks for confirmation in a native dialog before anything is removed.
  uninstall: (removeConfig) => call("app.uninstall", { removeConfig }),
  drives: () => call("setup.drives"),
  suggestedFolders: () => call("setup.suggestedFolders"),
  // The password is sent once and not kept by the page or by Go; it may be
  // left out once the storage exists.
  setup: (repository, sources, password) => call("setup.run", { repository, sources, password }),
  pickFolder: (start) => call("dialog.pickFolder", { start: start || "" }),
  status: (withSnapshots) => call("status.get", { withSnapshots }),
  backupNow: (job) => call("job.backupNow", { job }),
  pause: () => call("task.pause"),
  resume: () => call("task.resume"),
  // Go asks for confirmation in a native dialog before deletion is allowed
  // again.
  releaseHold: () => call("hold.release"),
  snapshots: (job) => call("snapshots.list", { job }),
  listFolder: (snapshot, folder) => call("snapshots.ls", { snapshot, folder: folder || "" }),
  config: () => call("config.get"),
  // Calls that rewrite the file fail with "hand_edited" until the user
  // agreed to overwrite a file edited outside Ouroboros.
  saveJob: (job, isNew, overwriteHandEdited) => call("config.saveJob", { job, isNew, overwriteHandEdited }),
  // Go asks for confirmation in a native dialog before removing a job or
  // saving settings that allow more deletions.
  removeJob: (name, overwriteHandEdited) => call("config.removeJob", { name, overwriteHandEdited }),
  saveSettings: (settings, overwriteHandEdited) => call("config.saveSettings", { settings, overwriteHandEdited }),
  removedJobs: () => call("jobs.removed"),
  deletePreview: (name) => call("jobs.deletePreview", { name }),
  // Go asks for confirmation in a native dialog before deleting.
  deleteJob: (name, confirm) => call("jobs.delete", { name, confirm }),
  // An empty target restores to a new folder on the desktop. Go asks for
  // confirmation in a native dialog before restoring over the originals.
  restore: (snapshot, paths, target, overOriginal) => call("restore.run", { snapshot, paths, target, overOriginal }),
  stopRestore: () => call("restore.cancel"),
  openRestored: () => call("restore.openFolder"),
});
