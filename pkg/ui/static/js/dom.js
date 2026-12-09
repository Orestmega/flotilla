// Small DOM toolkit: element builder, formatting helpers, dialogs and toasts.
import { t } from "./i18n.js";
import { icon } from "./icons.js";
import { closeAnimated } from "./motion.js";

let permit = () => true;
/** setPermit(fn) installs the access check used by allow() and the "can" attribute. */
export function setPermit(fn) { permit = fn; }
/**
 * allow("delete", "deployments", project) — may the signed-in user do this?
 * Without a project it means "in the project selected in the top bar".
 */
export const allow = (verb, resource, project) => permit(verb, resource, project);

/**
 * h("div", {class: "x", onclick: fn}, child, [children], "text")
 * h("a", {href, can: ["create", "deployments"]}) renders nothing when the
 * user's role does not allow that.
 */
export function h(tag, attrs, ...children) {
  if (attrs?.can && !permit(...attrs.can)) return null;
  const el = document.createElement(tag);
  if (attrs) {
    for (const [k, v] of Object.entries(attrs)) {
      if (v === undefined || v === null || v === false || k === "can") continue;
      if (k.startsWith("on") && typeof v === "function") on(el, k.slice(2), v);
      else if (k === "class") el.className = v;
      else if (k === "style" && typeof v === "object") Object.assign(el.style, v);
      else if (k === "value") el.value = v;
      else if (k === "checked" || k === "disabled" || k === "selected" || k === "readOnly") el[k] = Boolean(v);
      else if (k === "html") el.innerHTML = v; // only for trusted, static markup
      else el.setAttribute(k, v === true ? "" : String(v));
    }
  }
  append(el, children);
  return el;
}

function append(el, children) {
  for (const c of children) {
    if (c === null || c === undefined || c === false || c === true) continue;
    if (Array.isArray(c)) append(el, c);
    else el.appendChild(c instanceof Node ? c : document.createTextNode(String(c)));
  }
}

/** Replace the content of el. */
export function mount(el, ...children) {
  el.replaceChildren();
  append(el, children);
  return el;
}

/**
 * on(el, "click", fn) — attach an event handler that can be swapped later.
 * The real listener only dispatches to el._on[type], so patch() can move
 * handlers from a freshly rendered element onto the element already on screen.
 */
export function on(el, type, fn) {
  if (!el._on) el._on = {};
  if (!(type in el._on)) el.addEventListener(type, (e) => el._on[type]?.(e));
  el._on[type] = fn;
}

/**
 * patch(el, ...children) — like mount(), but updates the existing DOM in
 * place instead of replacing it. Unchanged elements stay, so live pages do
 * not flicker, keep their scroll position, hover state and animations.
 *
 * Special markers:
 *   node._keep = true    the exact node is reused across renders (logs, charts)
 *   data-key="x"         a different key replaces the element (e.g. tab content)
 *   data-sig="x"         same signature: keep the old element untouched
 */
export function patch(el, ...children) {
  const fresh = document.createDocumentFragment();
  append(fresh, children);
  morphChildren(el, fresh);
  return el;
}

function morphChildren(oldParent, newParent) {
  const next = [...newParent.childNodes];
  for (let i = 0; i < next.length; i++) {
    const n = next[i];
    const o = oldParent.childNodes[i];
    if (!o) oldParent.appendChild(n);
    else if (o === n) continue;
    // A kept node was moved out of this very tree while the new one was
    // built, so its old siblings have shifted up by one: insert it back
    // instead of replacing whatever now sits at its position.
    else if (n._keep && !o._keep) oldParent.insertBefore(n, o);
    else if (n._keep || o._keep) oldParent.replaceChild(n, o);
    else if (similar(o, n)) morphNode(o, n);
    // A block appeared (e.g. a "rolling out" notice) or disappeared: shift
    // around it instead of morphing every following sibling into its
    // neighbour, which would rebuild the rest of the page.
    else if (next[i + 1] && similar(o, next[i + 1])) oldParent.insertBefore(n, o);
    else if (o.nextSibling && similar(o.nextSibling, n)) { oldParent.removeChild(o); i--; }
    else if (sameKind(o, n)) morphNode(o, n);
    else oldParent.replaceChild(n, o);
  }
  while (oldParent.childNodes.length > next.length) oldParent.removeChild(oldParent.lastChild);
}

// similar: same kind of node and, for elements, the same classes, i.e.
// very likely the same block of the page in its next state.
function similar(o, n) {
  return sameKind(o, n) && (o.nodeType !== 1 || o.getAttribute("class") === n.getAttribute("class"));
}

function sameKind(o, n) {
  if (o.nodeType !== n.nodeType || o.nodeName !== n.nodeName) return false;
  if (o.nodeType !== 1) return true;
  if (o.namespaceURI !== n.namespaceURI) return false;
  if (o.getAttribute("data-key") !== n.getAttribute("data-key")) return false;
  const so = o.getAttribute("data-sig"), sn = n.getAttribute("data-sig");
  return so === sn || (so === null && sn === null);
}

const FORM_TAGS = new Set(["INPUT", "TEXTAREA", "SELECT"]);

function morphNode(o, n) {
  if (o.nodeType !== 1) {
    if (o.nodeValue !== n.nodeValue) o.nodeValue = n.nodeValue;
    return;
  }
  if (o.hasAttribute("data-sig")) return; // identical signature: keep as is
  for (const a of [...o.attributes]) if (!n.hasAttribute(a.name)) o.removeAttribute(a.name);
  for (const a of n.attributes) if (o.getAttribute(a.name) !== a.value) o.setAttribute(a.name, a.value);
  if (FORM_TAGS.has(o.tagName)) {
    // never overwrite what the user is typing or choosing
    if (document.activeElement !== o) {
      if (o.type === "checkbox" || o.type === "radio") o.checked = n.checked;
    }
  } else if ("disabled" in n && o.disabled !== n.disabled) {
    o.disabled = n.disabled;
  }
  if (o._on) for (const type of Object.keys(o._on)) if (!n._on || !(type in n._on)) o._on[type] = null;
  if (n._on) for (const [type, fn] of Object.entries(n._on)) on(o, type, fn);
  morphChildren(o, n);
}

export const link = (href, ...children) => h("a", { href }, ...children);

// ------------------------------------------------------------ formatting

export function age(ts) {
  if (!ts) return "";
  const s = Math.max(0, (Date.now() - new Date(ts).getTime()) / 1000);
  if (s < 60) return t("time.s", { n: Math.floor(s) });
  if (s < 3600) return t("time.m", { n: Math.floor(s / 60) });
  if (s < 86400) return t("time.h", { n: Math.floor(s / 3600) });
  return t("time.d", { n: Math.floor(s / 86400) });
}

export function dateTime(ts) {
  return ts ? new Date(ts).toLocaleString() : "";
}

export function parseCPU(v) {
  if (v === undefined || v === null || v === "") return 0;
  v = String(v);
  return v.endsWith("m") ? parseInt(v, 10) : Math.round(parseFloat(v) * 1000);
}

const memUnits = { Ki: 2 ** 10, Mi: 2 ** 20, Gi: 2 ** 30, Ti: 2 ** 40, k: 1e3, K: 1e3, M: 1e6, G: 1e9, T: 1e12 };
export function parseMem(v) {
  if (v === undefined || v === null || v === "") return 0;
  const m = String(v).match(/^([\d.]+)([A-Za-z]*)$/);
  return m ? parseFloat(m[1]) * (memUnits[m[2]] || 1) : 0;
}

export const fmtCPU = (m) => (m % 1000 === 0 ? String(m / 1000) : (m / 1000).toFixed(2).replace(/0+$/, "").replace(/\.$/, ""));

export function fmtMem(b) {
  for (const [u, n] of [["GB", 2 ** 30], ["MB", 2 ** 20], ["KB", 2 ** 10]]) {
    if (b >= n) return (b / n).toFixed(1).replace(/\.0$/, "") + " " + u;
  }
  return Math.round(b) + " B";
}

/** Split a command line into arguments, honouring quotes. */
export function splitCommand(s) {
  const out = [];
  let cur = "", quote = null, has = false;
  for (let i = 0; i < s.length; i++) {
    const c = s[i];
    if (quote) {
      if (c === quote) quote = null;
      else if (c === "\\" && quote === '"' && s[i + 1] === '"') { cur += '"'; i++; }
      else cur += c;
    } else if (c === '"' || c === "'") { quote = c; has = true; }
    else if (/\s/.test(c)) { if (cur || has) out.push(cur); cur = ""; has = false; }
    else cur += c;
  }
  if (cur || has) out.push(cur);
  return out;
}

export function joinCommand(args) {
  return (args || []).map((a) => (a === "" || /[\s"']/.test(a) ? `"${a.replace(/"/g, '\\"')}"` : a)).join(" ");
}

export function parseKV(s) {
  const out = {};
  for (const part of String(s || "").split(",")) {
    const [k, ...rest] = part.split("=");
    if (k && k.trim()) out[k.trim()] = rest.join("=").trim();
  }
  return out;
}

export const fmtKV = (m) => Object.entries(m || {}).map(([k, v]) => `${k}=${v}`).join(", ");

// ------------------------------------------------------------ small components

export function pill(text, cls = "info", title) {
  return h("span", { class: `pill ${cls}`, title }, text);
}

export function meter(label, used, total, fmt) {
  const pct = total > 0 ? Math.min(100, (used / total) * 100) : 0;
  return h("div", { class: "meter" },
    h("div", { class: "meter-label" }, h("span", null, label), h("span", null, `${fmt(used)} / ${fmt(total)}`)),
    h("div", { class: "bar" }, h("div", { class: pct > 80 ? "high" : "", style: { width: pct + "%" } })));
}

export function empty(text, ...actions) {
  return h("div", { class: "empty" }, h("p", null, text), actions.length ? h("div", { class: "row center" }, actions) : null);
}

/** emptyState("apps", title, text, ...actions) — a richer empty placeholder. */
export function emptyState(ico, title, text, ...actions) {
  return h("div", { class: "empty" }, icon(ico, 28), h("h3", null, title), text ? h("p", null, text) : null,
    actions.length ? h("div", { class: "row center" }, actions) : null);
}

/** Small colored square with the initials of a name. */
export function avatar(name) {
  let hash = 0;
  for (const ch of name) hash = (hash * 31 + ch.charCodeAt(0)) >>> 0;
  const hue = hash % 360;
  return h("span", { class: "avatar", style: { background: `linear-gradient(135deg, hsl(${hue} 70% 50%), hsl(${(hue + 40) % 360} 70% 40%))` } }, name.replace(/[^a-z0-9]/gi, "").slice(0, 2) || "?");
}

/** iconButton("edit", label, onclick, cls) */
export function iconButton(ico, label, onclick, cls = "") {
  return h("button", { class: `btn ${cls}`, type: "button", onclick, title: label }, icon(ico, 15), label ? h("span", null, label) : null);
}

export function infoGrid(rows) {
  return h("dl", { class: "info" }, rows.filter(Boolean).map(([k, v]) => [h("dt", null, k), h("dd", null, v === "" || v == null ? "—" : v)]));
}

export function button(label, onclick, cls = "") {
  return h("button", { class: `btn ${cls}`, type: "button", onclick }, label);
}

/** Run an async action with the button disabled; report errors as a toast. */
export async function busy(btn, fn) {
  btn.disabled = true;
  try {
    return await fn();
  } catch (e) {
    toast(e.message, "bad");
  } finally {
    btn.disabled = false;
  }
}

export function copyText(text) {
  navigator.clipboard?.writeText(text).then(() => toast(t("common.copied")), () => toast(t("common.copyFailed"), "bad"));
}

export function copyBox(text) {
  return h("div", { class: "copybox" }, h("code", null, text), button(t("common.copy"), () => copyText(text), "small"));
}

// ------------------------------------------------------------ toasts & dialogs

export function toast(message, type = "ok") {
  let box = document.getElementById("toasts");
  if (!box) {
    box = h("div", { id: "toasts" });
    document.body.appendChild(box);
  }
  const el = h("div", { class: `toast ${type}` }, icon(type === "bad" ? "alert" : "check", 16), h("span", null, message));
  box.appendChild(el);
  setTimeout(() => el.classList.add("hide"), 3500);
  setTimeout(() => el.remove(), 4000);
}

/** Open a modal. Returns a function that closes it. */
export function modal({ title, body, actions = [], wide = false, onClose }) {
  let closed = false;
  const close = () => {
    if (closed) return;
    closed = true;
    document.removeEventListener("keydown", onKey);
    closeAnimated(overlay);
    onClose?.();
  };
  const onKey = (e) => { if (e.key === "Escape") close(); };
  const overlay = h("div", { class: "modal", onclick: (e) => { if (e.target === overlay) close(); } },
    h("div", { class: `modal-box ${wide ? "wide" : ""}` },
      h("div", { class: "modal-head" }, h("span", null, title), h("button", { class: "icon-btn", onclick: close, "aria-label": t("common.close") }, icon("x", 16))),
      h("div", { class: "modal-body" }, body),
      actions.length ? h("div", { class: "modal-foot" }, actions.map((a) => button(a.label, () => a.onClick(close), a.class))) : null));
  document.body.appendChild(overlay);
  document.addEventListener("keydown", onKey);
  return close;
}

/** Ask for confirmation. Resolves to true/false. */
export function confirmDialog({ title, message, confirmLabel, danger = false, extra = null }) {
  return new Promise((resolve) => {
    let answered = false;
    modal({
      title,
      body: h("div", null, h("p", null, message), extra),
      actions: [
        { label: t("common.cancel"), onClick: (close) => close() },
        { label: confirmLabel || t("common.confirm"), class: danger ? "danger solid" : "primary", onClick: (close) => { answered = true; close(); resolve(true); } },
      ],
      onClose: () => { if (!answered) resolve(false); },
    });
  });
}
