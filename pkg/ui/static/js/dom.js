// Small DOM toolkit: element builder, formatting helpers, dialogs and toasts.
import { t, locale, decimal } from "./i18n.js";
import { icon } from "./icons.js";
import { closeAnimated, leave } from "./motion.js";
import { append, hold, mount, on, settle } from "./morph.js";

export { mount, on, patch } from "./morph.js";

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
 * title becomes a tooltip (see tooltip.js) and names elements without text.
 */
export function h(tag, attrs, ...children) {
  if (attrs?.can && !permit(...attrs.can)) return null;
  const el = document.createElement(tag);
  if (attrs) {
    for (const [k, v] of Object.entries(attrs)) {
      if (v === undefined || v === null || v === false || k === "can") continue;
      if (k.startsWith("on") && typeof v === "function") on(el, k.slice(2), v);
      else if (k === "class") el.className = v;
      else if (k === "style" && typeof v === "object") setStyle(el, v);
      else if (k === "title") el.setAttribute("data-tip", v);
      else if (k === "value") el.value = v;
      else if (k === "checked" || k === "disabled" || k === "selected" || k === "readOnly") el[k] = Boolean(v);
      else if (k === "html") el.innerHTML = v; // only for trusted, static markup
      else el.setAttribute(k, v === true ? "" : String(v));
    }
  }
  append(el, children);
  if (attrs?.title && !attrs["aria-label"] && !el.textContent) el.setAttribute("aria-label", attrs.title);
  return el;
}

function setStyle(el, style) {
  for (const [k, v] of Object.entries(style)) {
    if (v === undefined || v === null || v === false) continue;
    if (k.startsWith("--")) el.style.setProperty(k, v); // plain assignment ignores custom properties
    else el.style[k] = v;
  }
}

export const link = (href, ...children) => h("a", { href }, ...children);

// ------------------------------------------------------------ formatting

export function age(ts) {
  if (!ts) return "";
  const s = Math.max(0, (Date.now() - new Date(ts).getTime()) / 1000);
  if (s < 5) return t("time.now");
  if (s < 60) return t("time.s", { n: Math.floor(s) });
  if (s < 3600) return t("time.m", { n: Math.floor(s / 60) });
  if (s < 86400) return t("time.h", { n: Math.floor(s / 3600) });
  return t("time.d", { n: Math.floor(s / 86400) });
}

export function dateTime(ts) {
  return ts ? new Date(ts).toLocaleString(locale()) : "";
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

export const fmtCPU = (m) => decimal(m % 1000 === 0 ? String(m / 1000) : (m / 1000).toFixed(2).replace(/0+$/, "").replace(/\.$/, ""));

export function fmtMem(b) {
  for (const [u, n] of [["GB", 2 ** 30], ["MB", 2 ** 20], ["KB", 2 ** 10]]) {
    if (b >= n) return decimal((b / n).toFixed(1).replace(/\.0$/, "")) + " " + t(`unit.${u}`);
  }
  return Math.round(b) + " " + t("unit.B");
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

/** level(percent): how worrying a share of something limited is. */
export const level = (pct) => (pct > 95 ? "full" : pct > 80 ? "high" : "");

/** share(used, total) is a percentage between 0 and 100. */
export const share = (used, total) => (total > 0 ? Math.min(100, (used / total) * 100) : 0);

/**
 * loadBar(percent, "mem"): a bar that is filled so far; tone "mem" gives it
 * the memory colour. The filling is as wide as the bar and shifted to the
 * left, because that can glide without laying the page out for every frame.
 */
export function loadBar(pct, tone = "") {
  return h("span", { class: `bar ${tone}` }, h("i", { class: level(pct), style: { translate: `${pct - 100}cqw` } }));
}

/** meter("Memory", used, total, fmtMem, "mem"): a labelled bar. */
export function meter(label, used, total, fmt, tone = "") {
  return h("div", { class: "meter" },
    h("div", { class: "meter-label" }, h("span", null, label), h("span", null, h("b", null, fmt(used)), ` / ${fmt(total)}`)),
    loadBar(share(used, total), tone));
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
  return h("span", { class: "avatar", "data-name": name, style: { background: `linear-gradient(135deg, hsl(${hue} 70% 50%), hsl(${(hue + 40) % 360} 70% 40%))` } }, name.replace(/[^a-z0-9]/gi, "").slice(0, 2) || "?");
}

/**
 * iconButton("edit", label, onclick, cls). With the class "icon-only" the
 * label is not shown but names the button and appears as its tooltip.
 */
export function iconButton(ico, label, onclick, cls = "") {
  const bare = cls.split(" ").includes("icon-only");
  return h("button", { class: `btn ${cls}`, type: "button", onclick, title: bare ? label : undefined }, icon(ico, 15), bare || !label ? null : h("span", null, label));
}

export function infoGrid(rows) {
  return h("dl", { class: "info" }, rows.filter(Boolean).map(([k, v]) => [h("dt", null, k), h("dd", null, v === "" || v == null ? "—" : v)]));
}

/** A password field with a button that shows what was typed, and a word when Caps Lock is on. */
export function passwordInput(attrs = {}) {
  const input = h("input", { type: "password", required: true, ...attrs });
  const caps = h("span", { class: "hint warn-text hidden" }, t("ui.capsLock"));
  const eye = h("button", {
    type: "button", class: "icon-btn", tabindex: "-1", title: t("ui.showPassword"),
    onclick: () => {
      const hidden = input.type === "password";
      input.type = hidden ? "text" : "password";
      eye.dataset.tip = t(hidden ? "ui.hidePassword" : "ui.showPassword");
      eye.setAttribute("aria-label", eye.dataset.tip);
      mount(eye, icon(hidden ? "eyeOff" : "eye", 15));
      input.focus();
    },
  }, icon("eye", 15));
  for (const type of ["keydown", "keyup"]) on(input, type, (e) => caps.classList.toggle("hidden", !e.getModifierState?.("CapsLock")));
  on(input, "blur", () => caps.classList.add("hidden"));
  return { input, el: [h("span", { class: "password" }, input, eye), caps] };
}

export function button(label, onclick, cls = "") {
  return h("button", { class: `btn ${cls}`, type: "button", onclick }, label);
}

/** Run an async action with a spinner on the button; report errors as a toast. */
export async function busy(btn, fn) {
  if (btn._hold) return undefined; // still at it
  const release = hold(btn);
  btn.disabled = true;
  btn.classList.add("busy");
  try {
    return await fn();
  } catch (e) {
    toast(e.message, "bad");
    return undefined;
  } finally {
    btn.disabled = false;
    btn.classList.remove("busy");
    release();
  }
}

async function toClipboard(text) {
  if (navigator.clipboard) return navigator.clipboard.writeText(text);
  // Browsers offer the clipboard API only on localhost and over HTTPS.
  const area = h("textarea", { value: text, style: { position: "fixed", opacity: 0 } });
  document.body.appendChild(area);
  area.select();
  const ok = document.execCommand("copy");
  area.remove();
  if (!ok) throw new Error("copy failed");
}

export function copyText(text) {
  return toClipboard(text).then(() => toast(t("common.copied")), () => toast(t("common.copyFailed"), "bad"));
}

/** A button that copies text() and says so itself, without a toast. */
export function copyButton(text, cls = "small") {
  const label = (ico, key) => [icon(ico, 13), h("span", null, t(key))];
  return h("button", {
    class: `btn copy ${cls}`, type: "button",
    onclick: async (e) => {
      const btn = e.currentTarget;
      if (btn._hold) return;
      try {
        await toClipboard(text());
      } catch {
        toast(t("common.copyFailed"), "bad");
        return;
      }
      const release = hold(btn);
      btn.style.minWidth = `${btn.offsetWidth}px`; // the row must not jump
      btn.classList.add("done");
      mount(btn, label("check", "common.copied"));
      setTimeout(() => {
        btn.classList.remove("done");
        mount(btn, label("copy", "common.copy"));
        release();
      }, 1600);
    },
  }, label("copy", "common.copy"));
}

export function copyBox(text) {
  return h("div", { class: "copybox" }, h("code", null, text), copyButton(() => text));
}

// ------------------------------------------------------------ toasts & dialogs

const MAX_TOASTS = 4;

/**
 * toast("Saved") or toast(error.message, "bad"). Problems stay longer; a toast
 * waits while the mouse is over it. action: {label, run} adds a button.
 */
export function toast(message, type = "ok", { action, timeout = type === "bad" ? 9000 : 3500 } = {}) {
  let box = document.getElementById("toasts");
  if (!box) {
    box = h("div", { id: "toasts" });
    document.body.appendChild(box);
  }
  const live = [...box.children].filter((x) => !x._leaving);
  live.find((x) => x._message === message)?._close(); // the same news again replaces the old one
  live.slice(0, Math.max(0, live.length + 1 - MAX_TOASTS)).forEach((x) => x._close());

  let timer = null;
  const wait = () => { clearTimeout(timer); timer = timeout ? setTimeout(close, timeout) : null; };
  const close = () => {
    clearTimeout(timer);
    if (el._leaving) return;
    el._leaving = true;
    leave(el);
  };
  const el = h("div", { class: `toast ${type}`, role: type === "bad" ? "alert" : "status", onmouseenter: () => clearTimeout(timer), onmouseleave: wait },
    icon(type === "bad" ? "alert" : type === "info" ? "refresh" : "check", 16),
    h("span", { class: "toast-text" }, message),
    action ? h("button", { class: "btn small", type: "button", onclick: () => { close(); action.run(); } }, action.label) : null,
    h("button", { class: "icon-btn", type: "button", onclick: close, "aria-label": t("common.close") }, icon("x", 14)));
  el._message = message;
  el._close = close;
  box.appendChild(el);
  wait();
  return close;
}

// Dialogs on screen, the top one last. Only that one can be used: everything
// behind it is inert, which also keeps the Tab key inside.
const dialogs = [];

function onDialogKey(e) {
  const top = dialogs[dialogs.length - 1];
  if (!top || e.defaultPrevented) return;
  if (e.key === "Escape") {
    e.preventDefault();
    top.close();
  } else if (e.key === "Enter" && !e.isComposing && e.target.matches?.("input:not([type=checkbox]):not([type=radio])")) {
    const main = top.overlay.querySelector(".modal-foot .btn.primary, .modal-foot .btn.solid");
    if (main && !e.target.form) main.click();
  }
}

let locks = 0;
/**
 * lockScroll() keeps the page still while something covers it; the returned
 * function lets go. The cover may then use the scrollbar's place as well.
 */
export function lockScroll() {
  const html = document.documentElement;
  if (!locks++) {
    html.style.setProperty("--gutter", `${innerWidth - html.clientWidth}px`);
    html.classList.add("modal-open");
  }
  let held = true;
  return () => {
    if (held && !--locks) html.classList.remove("modal-open");
    held = false;
  };
}

/** Open a modal; actions are [{label, class, onClick(close, button)}]. Returns a function that closes it. */
export function modal({ title, body, actions = [], wide = false, onClose }) {
  const before = document.activeElement;
  const unlock = lockScroll();
  const titleId = `dialog-${Date.now().toString(36)}-${dialogs.length}`;
  let closed = false;
  const close = () => {
    if (closed) return;
    closed = true;
    dialogs.splice(dialogs.indexOf(entry), 1);
    entry.silenced.forEach((el) => { el.inert = false; });
    if (!dialogs.length) document.removeEventListener("keydown", onDialogKey);
    if (before?.isConnected) before.focus?.({ preventScroll: true });
    closeAnimated(overlay, unlock);
    onClose?.();
  };
  // Closing on a click outside, but not when a text selection merely ends there.
  let pressedOutside = false;
  const overlay = h("div", {
    class: "modal",
    onpointerdown: (e) => { pressedOutside = e.target === overlay; },
    onclick: (e) => { if (e.target === overlay && pressedOutside) close(); },
  },
  h("div", { class: `modal-box ${wide ? "wide" : ""}`, role: "dialog", "aria-modal": "true", "aria-labelledby": titleId, tabindex: "-1" },
    h("div", { class: "modal-head" }, h("span", { id: titleId }, title), h("button", { class: "icon-btn", type: "button", onclick: close, "aria-label": t("common.close") }, icon("x", 16))),
    h("div", { class: "modal-body" }, body),
    actions.length ? h("div", { class: "modal-foot" }, actions.map((a) => button(a.label, (e) => a.onClick(close, e.currentTarget), a.class))) : null));
  const entry = { overlay, close, silenced: [] };
  for (const el of document.body.children) {
    if (el.inert || el.id === "toasts" || el.id === "tip") continue;
    el.inert = true;
    entry.silenced.push(el);
  }
  document.body.appendChild(settle(overlay));
  if (!dialogs.length) document.addEventListener("keydown", onDialogKey);
  dialogs.push(entry);
  // Start where the user will most likely act: the first field, otherwise the
  // main button, but never one that destroys something.
  const first = overlay.querySelector(".modal-body :is(input, select, textarea):not([type=checkbox]):not([readonly]):not([disabled])")
    || (overlay.querySelector(".modal-foot .solid") ? overlay.querySelector(".modal-foot .btn") : overlay.querySelector(".modal-foot .btn.primary"))
    || overlay.querySelector(".modal-box");
  first.focus({ preventScroll: true });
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
