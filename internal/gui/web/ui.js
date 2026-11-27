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
