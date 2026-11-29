// Small helpers shared by the screens.

// el creates an element. Attributes set to false, null or undefined are
// left out, true sets an empty attribute; children may be strings, nodes,
// or null to skip. Text always goes in as text, never as markup.
export function el(tag, attrs = {}, ...children) {
  const e = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs)) {
    if (v === false || v === null || v === undefined) {
      continue;
    }
    if (k === "value") {
      e.value = v;
    } else if (k === "checked") {
      e.checked = v;
    } else {
      e.setAttribute(k, v === true ? "" : String(v));
    }
  }
  for (const c of children) {
    if (c !== null && c !== undefined) {
      e.append(c);
    }
  }
  return e;
}

// formatBytes writes a size with binary units, as the command line does.
export function formatBytes(n) {
  const units = ["B", "KB", "MB", "GB", "TB"];
  let v = Number(n) || 0;
  let i = 0;
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024;
    i++;
  }
  return `${i === 0 || v >= 100 ? Math.round(v) : v.toFixed(1)} ${units[i]}`;
}

const counts = new Intl.NumberFormat("en-US");

// formatCount writes a count with thousands separators, in the page's
// language.
export function formatCount(n) {
  return counts.format(Number(n) || 0);
}

function norm(p) {
  let s = String(p).toLowerCase();
  while (s.length > 3 && s.endsWith("\\")) {
    s = s.slice(0, -1);
  }
  return s;
}

// samePath compares Windows paths, which ignore case.
export function samePath(a, b) {
  return norm(a) === norm(b);
}

// isWithin reports whether inner is outer or a folder below it.
export function isWithin(inner, outer) {
  const i = norm(inner);
  const o = norm(outer);
  if (!i || !o) {
    return false;
  }
  return i === o || i.startsWith(o.endsWith("\\") ? o : `${o}\\`);
}

const dayMonth = new Intl.DateTimeFormat("en-GB", { day: "numeric", month: "short" });
const longDate = new Intl.DateTimeFormat("en-GB", { day: "numeric", month: "long", year: "numeric" });
const clock = new Intl.DateTimeFormat("en-GB", { hour: "2-digit", minute: "2-digit", hour12: false });

function startOfDay(d) {
  return new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime();
}

// formatWhen writes a time near now as "today 14:02", "yesterday 14:02",
// "tomorrow 14:02" or "23 Nov 14:02", in local time.
export function formatWhen(iso, now = new Date()) {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) {
    return "";
  }
  const days = Math.round((startOfDay(d) - startOfDay(now)) / 86400000);
  const day = days === 0 ? "today" : days === -1 ? "yesterday" : days === 1 ? "tomorrow" : dayMonth.format(d);
  return `${day} ${clock.format(d)}`;
}

// formatDate writes a date as "14 March 2025".
export function formatDate(iso) {
  const d = new Date(iso);
  return Number.isNaN(d.getTime()) ? "" : longDate.format(d);
}

// bar draws a progress bar filled to fraction; the page's security
// policy refuses style attributes written in the markup.
export function bar(fraction) {
  const b = el("div", { class: "bar", role: "progressbar" }, el("div"));
  setBar(b, fraction);
  return b;
}

// setBar moves a bar made by bar() in place, for screens that must not be
// rebuilt on every progress event.
export function setBar(b, fraction) {
  const f = Math.max(0, Math.min(1, Number(fraction) || 0));
  b.firstChild.style.width = `${f * 100}%`;
  b.setAttribute("aria-valuenow", String(Math.round(f * 100)));
}

// show replaces the content of root, skipping null parts.
export function show(root, ...parts) {
  root.replaceChildren(...parts.filter((p) => p !== null && p !== undefined));
}
