import { api } from "./bridge.js";
import { text } from "./strings.js";
import { startSetup } from "./setup.js";
import { el } from "./ui.js";

const root = document.getElementById("app");

function row(list, term, value) {
  list.append(el("dt", {}, term), el("dd", {}, value));
}

// showMain is the main window until its screens arrive (M8.6): the
// versions and a summary of the status.
async function showMain() {
  const info = el("dl");
  const status = el("p", {}, text.loading);
  const refresh = el("button", { type: "button" }, text.refresh);
  root.replaceChildren(
    el("div", { class: "header" }, el("h1", {}, text.title)),
    info,
    el("section", {}, el("h2", {}, text.status), status, refresh),
  );
  const load = async () => {
    status.textContent = text.loading;
    try {
      const s = await api.status(false);
      status.textContent = [
        s.running ? text.running : text.idle,
        !s.task || !s.task.installed ? text.noTask : s.task.paused ? text.paused : text.scheduled,
        `${text.jobs}: ${(s.jobs || []).map((j) => j.name).join(", ")}`,
      ].join(" ");
    } catch (e) {
      status.textContent = `${text.error}: ${e.message}`;
    }
  };
  refresh.addEventListener("click", load);
  try {
    const i = await api.appInfo();
    row(info, text.version, i.version);
    row(info, text.installedVersion, i.installedVersion || text.notInstalled);
  } catch (e) {
    info.append(el("p", { class: "error" }, `${text.error}: ${e.message}`));
  }
  await load();
}

async function start() {
  document.title = text.title;
  let info;
  try {
    info = await api.appInfo();
  } catch (e) {
    root.replaceChildren(el("p", { class: "error" }, `${text.error}: ${e.message}`));
    return;
  }
  if (info.setupNeeded) {
    startSetup(root, showMain);
  } else {
    showMain();
  }
}

start();
