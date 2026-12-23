// Command palette (Ctrl+K): jump to any page, object or action.
import { h, mount, lockScroll } from "./dom.js";
import { closeAnimated } from "./motion.js";
import { icon } from "./icons.js";
import { t } from "./i18n.js";
import { state } from "./state.js";
import { rank, marks } from "./search.js";

const MOST = 60; // rows on screen at once

let open = null;

/** initPalette(entries): entries() returns {pages, actions}, each [{label, icon, run, hint}]. */
export function initPalette(entries) {
  document.addEventListener("keydown", (e) => {
    // e.code is the physical key: the shortcut has to work with a Ukrainian layout too
    const letterK = e.code === "KeyK" || String(e.key).toLowerCase() === "k";
    const typing = /^(INPUT|TEXTAREA|SELECT)$/.test(document.activeElement?.tagName) || document.activeElement?.isContentEditable;
    const slash = (e.key === "/" || e.code === "Slash") && !e.ctrlKey && !e.metaKey && !e.altKey && !e.shiftKey && !typing;
    if (!(letterK && (e.ctrlKey || e.metaKey) && !e.shiftKey && !e.altKey) && !slash) return;
    if (!entries()) return; // not signed in
    e.preventDefault();
    if (open) close();
    else show(entries);
  });
}

export function showPalette(entries) { show(entries); }

let before = null;
let unlock = null;
function close() {
  if (!open) return;
  closeAnimated(open, unlock);
  open = null;
  if (before?.isConnected) before.focus?.({ preventScroll: true });
}

function items(entries) {
  const { pages, actions } = entries();
  const list = [];
  const add = (group, label, ico, run, hint = "") => list.push({ group, label, icon: ico, run, hint });
  const go = (...parts) => () => { location.hash = `#/${parts.map(encodeURIComponent).join("/")}`; };
  const name = (o) => o.metadata.name;
  for (const p of pages) add(t("ui.pages"), p.label, p.icon, p.run);
  for (const a of actions) add(t("palette.actions"), a.label, a.icon, a.run, a.hint);
  for (const d of state.deployments) add(t("nav.apps"), name(d), "apps", go("apps", name(d)));
  for (const d of state.daemonsets) add(t("nav.apps"), name(d), "apps", go("daemonsets", name(d)), t("apps.everyNode"));
  for (const c of state.cronjobs) add(t("nav.jobs"), name(c), "calendar", go("cronjobs", name(c)), c.spec.schedule);
  for (const j of state.jobs) add(t("nav.jobs"), name(j), "clock", go("jobs", name(j)));
  for (const s of state.services) add(t("nav.services"), name(s), "globe", go("services", name(s)), s.spec.ports.map((p) => `:${p.port}`).join(" "));
  for (const r of state.ingresses) add(t("nav.routes"), name(r), "route", go("routes", name(r), "edit"), (r.spec.rules || []).map((x) => x.host).filter(Boolean).join(" "));
  for (const c of state.configmaps) add(t("nav.config"), name(c), "file", go("config", "configmap", name(c)));
  for (const s of state.secrets) add(t("nav.config"), name(s), "key", go("config", "secret", name(s)));
  for (const n of state.nodes) add(t("nav.nodes"), name(n), "server", go("nodes", name(n)));
  for (const p of state.pods) add(t("nav.pods"), name(p), "layers", go("pods", name(p)));
  return list;
}

function show(entries) {
  close();
  before = document.activeElement;
  const all = items(entries);
  let found = all;
  let index = 0;
  let rows = [];

  const listEl = h("div", { class: "palette-list", role: "listbox", id: "palette-list" });
  const input = h("input", {
    class: "palette-input", placeholder: t("palette.placeholder"), "aria-label": t("palette.search"), spellcheck: "false", autocomplete: "off",
    role: "combobox", "aria-expanded": "true", "aria-controls": "palette-list",
    oninput: () => { found = rank(all, input.value); draw(); },
    onkeydown: (e) => {
      const last = rows.length - 1;
      const to = { ArrowDown: index >= last ? 0 : index + 1, ArrowUp: index <= 0 ? last : index - 1, PageDown: Math.min(last, index + 8), PageUp: Math.max(0, index - 8) }[e.key];
      if (to !== undefined) select(to, true);
      else if (e.key === "Enter" && found[index]) run(found[index]);
      else if (e.key === "Escape") close();
      else if (e.key !== "Tab") return;
      e.preventDefault(); // Tab stays here, and a dialog below must not hear Escape
    },
  });

  function select(i, scroll) {
    rows[index]?.classList.remove("active");
    rows[index]?.setAttribute("aria-selected", "false");
    index = i;
    const row = rows[i];
    if (!row) return;
    row.classList.add("active");
    row.setAttribute("aria-selected", "true");
    input.setAttribute("aria-activedescendant", row.id);
    if (!scroll) return;
    if (i === 0) listEl.scrollTop = 0; // with the heading above it
    else row.scrollIntoView({ block: "nearest" });
  }

  function draw() {
    rows = [];
    let group = null;
    const out = [];
    found.slice(0, MOST).forEach((it, i) => {
      if (it.group !== group) out.push(h("div", { class: "palette-group" }, group = it.group));
      const row = h("div", {
        class: "palette-item", role: "option", id: `palette-${i}`, "aria-selected": "false",
        onclick: () => run(it), onpointermove: () => { if (index !== i) select(i); },
      }, icon(it.icon, 16), h("span", { class: "palette-label" }, marks(it.label, input.value).map(([text, hit]) => (hit ? h("mark", null, text) : text))),
      it.hint ? h("span", { class: "palette-hint" }, it.hint) : null, h("kbd", { class: "palette-enter" }, "↵"));
      rows.push(row);
      out.push(row);
    });
    if (!found.length) out.push(h("div", { class: "palette-empty" }, icon("search", 20), h("div", null, t("palette.nothing"))));
    if (found.length > MOST) out.push(h("div", { class: "palette-more" }, t("ui.andMore", { n: found.length - MOST })));
    mount(listEl, out);
    listEl.scrollTop = 0;
    index = 0;
    select(0);
  }
  const run = (it) => { before = null; close(); it.run(); };

  const overlay = h("div", { class: "palette-overlay", onpointerdown: (e) => { if (e.target === overlay) { e.preventDefault(); close(); } } },
    h("div", { class: "palette", role: "dialog", "aria-modal": "true", "aria-label": t("palette.search") },
      h("div", { class: "palette-search" }, icon("search", 16), input, h("kbd", null, "esc")),
      listEl,
      h("div", { class: "palette-foot" },
        h("span", null, h("kbd", null, "↑"), h("kbd", null, "↓"), t("ui.keyMove")),
        h("span", null, h("kbd", null, "↵"), t("ui.keyOpen")),
        h("span", { class: "spacer" }),
        h("span", null, h("kbd", null, "Ctrl"), h("kbd", null, "K")))));
  open = overlay;
  unlock = lockScroll();
  document.body.appendChild(overlay);
  draw();
  input.focus();
}
