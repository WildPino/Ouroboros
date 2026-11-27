import { api } from "./bridge.js";
import { text } from "./strings.js";
import { startSetup } from "./setup.js";
import { showUninstall, showUpdate, startMain } from "./main.js";
import { el } from "./ui.js";

const root = document.getElementById("app");

// start chooses the first screen: uninstall when "Installed apps" opened
// the window, the first setup, the update offer, or the main window.
async function start() {
  document.title = text.title;
  let info;
  try {
    info = await api.appInfo();
  } catch (e) {
    root.replaceChildren(el("p", { class: "error" }, `${text.error}: ${e.message}`));
    return;
  }
  const showMain = () => startMain(root, info);
  if (info.uninstall) {
    showUninstall(root, null);
  } else if (info.setupNeeded) {
    startSetup(root, showMain);
  } else if (info.update === "available") {
    showUpdate(root, info, async () => {
      try {
        info = await api.appInfo();
      } catch {
        // The versions shown in Settings stay those known before.
      }
      startMain(root, info);
    });
  } else {
    showMain();
  }
}

start();
