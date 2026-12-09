// Command palette (Ctrl+K): jump to any page, object or action.
import { h } from "./dom.js";
import { closeAnimated } from "./motion.js";
import { icon } from "./icons.js";
import { t } from "./i18n.js";
import { state } from "./state.js";

let open = null;

export function initPalette(actions) {
  document.addEventListener("keydown", (e) => {
    const typing = /^(INPUT|TEXTAREA|SELECT)$/.test(document.activeElement?.tagName);
    if ((e.key === "k" && (e.ctrlKey || e.metaKey)) || (e.key === "/" && !typing)) {
      e.preventDefault();
      open ? close() : show(actions);
    }
  });
}

export function showPalette(actions) { show(actions); }

function close() {
  if (open) closeAnimated(open);
  open = null;
}

function items(actions) {
  const list = [];
  const add = (group, label, ico, run, hint = "") => list.push({ group, label, icon: ico, run, hint });
  for (const a of actions()) add(t("palette.actions"), a.label, a.icon, a.run, a.hint);
  const go = (hash) => () => { location.hash = hash; };
  for (const d of state.deployments) add(t("nav.apps"), d.metadata.name, "apps", go(`#/apps/${d.metadata.name}`));
  for (const d of state.daemonsets) add(t("nav.apps"), d.metadata.name, "apps", go(`#/daemonsets/${d.metadata.name}`), t("apps.everyNode"));
  for (const c of state.cronjobs) add(t("nav.jobs"), c.metadata.name, "clock", go(`#/cronjobs/${c.metadata.name}`), c.spec.schedule);
  for (const j of state.jobs) add(t("nav.jobs"), j.metadata.name, "clock", go(`#/jobs/${j.metadata.name}`));
  for (const s of state.services) add(t("nav.services"), s.metadata.name, "globe", go(`#/services/${s.metadata.name}`));
  for (const c of state.configmaps) add(t("nav.config"), c.metadata.name, "file", go(`#/config/configmap/${c.metadata.name}`));
  for (const s of state.secrets) add(t("nav.config"), s.metadata.name, "key", go(`#/config/secret/${s.metadata.name}`));
  for (const n of state.nodes) add(t("nav.nodes"), n.metadata.name, "server", go(`#/nodes/${n.metadata.name}`));
  for (const p of state.pods) add(t("nav.pods"), p.metadata.name, "layers", go(`#/pods/${p.metadata.name}`));
  return list;
}

function show(actions) {
  close();
  const all = items(actions);
  let filtered = all;
  let index = 0;
  const input = h("input", { class: "palette-input", placeholder: t("palette.placeholder"), autofocus: true });
  const listEl = h("div", { class: "palette-list" });
  const render = () => {
    listEl.replaceChildren();
    let lastGroup = null;
    filtered.slice(0, 60).forEach((it, i) => {
      if (it.group !== lastGroup) {
        listEl.appendChild(h("div", { class: "palette-group" }, it.group));
        lastGroup = it.group;
      }
      const row = h("div", { class: `palette-item ${i === index ? "active" : ""}`, onclick: () => run(it), onmousemove: () => { if (index !== i) { index = i; render(); } } },
        icon(it.icon, 16), h("span", { class: "palette-label" }, it.label), it.hint ? h("span", { class: "palette-hint" }, it.hint) : null);
      listEl.appendChild(row);
    });
    if (!filtered.length) listEl.appendChild(h("div", { class: "palette-empty" }, t("palette.nothing")));
    listEl.querySelector(".active")?.scrollIntoView({ block: "nearest" });
  };
  const run = (it) => { close(); it.run(); };
  input.addEventListener("input", () => {
    const q = input.value.toLowerCase().trim();
    filtered = !q ? all : all.filter((it) => `${it.label} ${it.group} ${it.hint}`.toLowerCase().includes(q))
      .sort((a, b) => a.label.toLowerCase().indexOf(q) - b.label.toLowerCase().indexOf(q));
    index = 0;
    render();
  });
  input.addEventListener("keydown", (e) => {
    if (e.key === "ArrowDown") { index = Math.min(index + 1, filtered.length - 1); render(); e.preventDefault(); }
    if (e.key === "ArrowUp") { index = Math.max(index - 1, 0); render(); e.preventDefault(); }
    if (e.key === "Enter" && filtered[index]) run(filtered[index]);
    if (e.key === "Escape") close();
  });
  open = h("div", { class: "palette-overlay", onclick: (e) => { if (e.target === open) close(); } },
    h("div", { class: "palette" },
      h("div", { class: "palette-search" }, icon("search", 16), input, h("kbd", null, "esc")),
      listEl));
  document.body.appendChild(open);
  render();
  input.focus();
}
