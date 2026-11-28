// The settings screen (docs/WIREFRAMES.md 5). Settings the screen does not
// show keep their values: Go changes only these fields.

import { api, BridgeError } from "./bridge.js";
import { text } from "./strings.js";
import { el, show } from "./ui.js";
import { fieldError, handEditedBox } from "./editor.js";

const MEMORY = [
  ["low", text.memoryLow],
  ["auto", text.memoryAuto],
  ["high", text.memoryHigh],
];
const PRIORITY = [
  ["idle", text.priorityIdle],
  ["below_normal", text.priorityBelowNormal],
  ["normal", text.priorityNormal],
];

// showSettings draws the settings under top, a function that returns the
// window's top bar; program is the "Program" section.
export async function showSettings(root, top, program) {
  const s = { values: null, defaults: null, errors: {}, message: "", saved: false, busy: false, handEdited: "" };
  show(root, top(), el("p", { class: "muted" }, text.loading));
  try {
    const c = await api.config();
    s.values = { ...c.settings };
    s.defaults = c.defaults;
  } catch (e) {
    show(root, top(), el("p", { class: "error" }, `${text.error}: ${e.message}`), ...program());
    return;
  }

  function input(key, attrs = {}) {
    const i = el("input", { id: key, value: s.values[key], disabled: s.busy, autocomplete: "off", spellcheck: "false", ...attrs });
    i.addEventListener("input", () => {
      s.values[key] = attrs.type === "number" ? Number(i.value) : i.value;
      s.saved = false;
    });
    return i;
  }

  function select(key, choices) {
    const sel = el("select", { id: key, disabled: s.busy });
    for (const [value, label] of choices) {
      sel.append(el("option", { value, selected: value === s.values[key] }, label));
    }
    sel.addEventListener("change", () => {
      s.values[key] = sel.value;
      s.saved = false;
    });
    return sel;
  }

  function row(key, label, control, def) {
    return [
      el("label", { for: key }, label),
      control,
      el("span", { class: "muted" }, def),
      s.errors[key] ? el("p", { class: "error span", role: "alert" }, s.errors[key]) : null,
    ].filter((x) => x !== null);
  }

  function labelOf(choices, value) {
    const c = choices.find(([v]) => v === value);
    return c ? c[1] : value;
  }

  function render() {
    const d = s.defaults;
    const battery = el("input", { type: "checkbox", id: "runOnBattery", checked: s.values.runOnBattery, disabled: s.busy });
    battery.addEventListener("change", () => {
      s.values.runOnBattery = battery.checked;
      s.saved = false;
    });
    const defaults = el("button", { type: "button", disabled: s.busy }, text.restoreDefaults);
    defaults.addEventListener("click", () => {
      s.values = { ...s.defaults };
      s.errors = {};
      s.saved = false;
      render();
    });
    const save = el("button", { type: "button", class: "primary", disabled: s.busy }, text.save);
    save.addEventListener("click", () => saveSettings(false));
    const notice = s.handEdited
      ? handEditedBox(
          s.handEdited,
          () => saveSettings(true),
          () => {
            s.handEdited = "";
            render();
          },
        )
      : null;
    show(
      root,
      top(),
      el("h2", {}, text.spaceTitle),
      el(
        "div",
        { class: "settings" },
        ...row("minFree", text.minFree, input("minFree", { maxlength: 32 }), text.defaultValue(d.minFree)),
        ...row("maxRepoSize", text.maxRepoSize, input("maxRepoSize", { maxlength: 32 }), text.defaultNoLimit),
      ),
      el("h2", {}, text.keepingTitle),
      el(
        "div",
        { class: "settings" },
        ...row("keepMinSnapshots", text.keepMin, input("keepMinSnapshots", { type: "number", min: 1, max: 1000 }), text.defaultValue(String(d.keepMinSnapshots))),
        ...row("protectNewerThan", text.protectNewer, input("protectNewerThan", { maxlength: 32 }), text.defaultValue(d.protectNewerThan)),
      ),
      el("h2", {}, text.performanceTitle),
      el(
        "div",
        { class: "settings" },
        ...row("memoryProfile", text.memory, select("memoryProfile", MEMORY), text.defaultValue(labelOf(MEMORY, d.memoryProfile))),
        ...row("processPriority", text.priority, select("processPriority", PRIORITY), text.defaultValue(labelOf(PRIORITY, d.processPriority))),
      ),
      el("p", {}, battery, " ", el("label", { for: "runOnBattery" }, text.runOnBattery)),
      s.message ? el("p", { class: s.saved ? "ok-text" : "error", role: "status" }, s.message) : null,
      notice,
      notice ? null : el("div", { class: "buttons" }, defaults, save),
      ...program(),
    );
  }

  async function saveSettings(overwrite) {
    s.busy = true;
    s.message = "";
    s.errors = {};
    render();
    try {
      await api.saveSettings(s.values, overwrite);
      s.saved = true;
      s.handEdited = "";
      s.message = text.saved;
    } catch (e) {
      s.saved = false;
      if (e instanceof BridgeError && e.code === "hand_edited") {
        s.handEdited = e.message;
      } else {
        s.handEdited = "";
        if (e instanceof BridgeError && e.code === "validation") {
          s.errors = { ...e.fields };
          s.message = Object.keys(e.fields).length ? "" : e.message;
        } else if (!(e instanceof BridgeError && e.code === "cancelled")) {
          s.message = e.message;
        }
      }
    }
    s.busy = false;
    render();
  }

  render();
}
