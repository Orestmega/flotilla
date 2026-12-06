// Instances (pods): list and detail with live logs.
import { del, enc } from "../api.js";
import { h, mount, age, dateTime, button, busy, toast, confirmDialog, infoGrid, empty } from "../dom.js";
import { t } from "../i18n.js";
import { state, pod, podApp, podStatus, podProblem } from "../state.js";
import { pageHeader, breadcrumb, podStatusPill, podAppLink, eventsTable, logViewer, openLogs } from "./common.js";

export function renderList(root) {
  let query = "", filter = "all", nodeFilter = "";
  const body = h("div");
  const nodeSelect = h("select", { onchange: (e) => { nodeFilter = e.target.value; draw(); } });
  mount(root,
    pageHeader(t("nav.pods"), t("pods.subtitle")),
    h("div", { class: "toolbar" },
      h("input", { type: "search", class: "search", placeholder: t("common.search"), oninput: (e) => { query = e.target.value.toLowerCase(); draw(); } }),
      h("select", { onchange: (e) => { filter = e.target.value; draw(); } },
        [["all", t("pods.filterAll")], ["running", t("pods.filterRunning")], ["problems", t("pods.filterProblems")], ["pending", t("pods.filterPending")]]
          .map(([v, l]) => h("option", { value: v }, l))),
      nodeSelect),
    body);

  function draw() {
    mount(nodeSelect, h("option", { value: "" }, t("pods.allNodes")),
      state.nodes.map((n) => h("option", { value: n.metadata.name, selected: n.metadata.name === nodeFilter }, n.metadata.name)));
    const pods = state.pods.filter((p) => {
      const s = podStatus(p);
      if (query && !p.metadata.name.toLowerCase().includes(query) && !(podApp(p) || "").includes(query)) return false;
      if (nodeFilter && p.spec.nodeName !== nodeFilter) return false;
      if (filter === "running") return s === "Running";
      if (filter === "problems") return podProblem(p) || (s === "Running" && !p.status.ready);
      if (filter === "pending") return s === "Pending" || s === "Unschedulable";
      return true;
    });
    if (!state.pods.length) return mount(body, empty(t("pods.empty")));
    mount(body, h("table", null,
      h("thead", null, h("tr", null, ["pods.name", "pods.app", "pods.status", "pods.restarts", "pods.node", "pods.address", "pods.age", ""].map((k) => h("th", null, k ? t(k) : "")))),
      h("tbody", null, pods.map((p) => h("tr", null,
        h("td", { class: "mono" }, h("a", { href: `#/pods/${enc(p.metadata.name)}` }, p.metadata.name)),
        h("td", null, podAppLink(p)),
        h("td", null, podStatusPill(p)),
        h("td", null, p.status.restartCount || 0),
        h("td", null, p.spec.nodeName ? h("a", { href: `#/nodes/${enc(p.spec.nodeName)}` }, p.spec.nodeName) : h("span", { class: "muted" }, t("pods.waiting"))),
        h("td", { class: "mono small" }, Object.values(p.status.ports || {}).map((port) => `${p.status.hostIP}:${port}`).join(", ") || "—"),
        h("td", { class: "muted" }, age(p.metadata.creationTimestamp)),
        h("td", { class: "right nowrap" },
          button(t("pods.logs"), () => openLogs(p.metadata.name), "small"),
          button(t("pods.restart"), (e) => restartPod(e.currentTarget, p.metadata.name), "small")))))));
  }
  draw();
  return { update: draw };
}

export function renderDetail(root, { name }) {
  const info = h("div");
  const events = h("div", { class: "card" });
  const viewer = logViewer(name);
  const header = h("div");

  mount(root,
    breadcrumb(h("a", { href: "#/pods" }, t("nav.pods")), name),
    header, info,
    h("div", { class: "card" }, h("h3", null, t("pods.logs")), viewer.el),
    h("h3", { class: "section-title" }, t("apps.tabEvents")), events);

  function draw() {
    const p = pod(name);
    if (!p) {
      mount(header, pageHeader(name, t("pods.gone")));
      mount(info);
      return;
    }
    mount(header, pageHeader(name, null, podStatusPill(p),
      button("↻ " + t("pods.restart"), (e) => restartPod(e.currentTarget, name))));
    const s = p.status;
    mount(info, h("div", { class: "card" }, infoGrid([
      [t("pods.app"), podAppLink(p)],
      [t("pods.node"), p.spec.nodeName ? h("a", { href: `#/nodes/${enc(p.spec.nodeName)}` }, p.spec.nodeName) : t("pods.waiting")],
      [t("pods.status"), [podStatusPill(p), s.message ? h("div", { class: "muted small" }, s.message) : null]],
      [t("pods.address"), Object.entries(s.ports || {}).map(([k, port]) => h("div", { class: "mono" }, `${k}: ${s.hostIP}:${port}`))],
      [t("pods.pid"), s.pid || "—"],
      [t("pods.started"), s.startedAt ? `${dateTime(s.startedAt)} (${age(s.startedAt)})` : "—"],
      [t("pods.restarts"), s.restartCount || 0],
      [t("pods.lastExit"), s.lastExitCode ?? "—"],
      [t("pods.created"), dateTime(p.metadata.creationTimestamp)],
    ])));
    mount(events, eventsTable(state.events.filter((e) => e.involvedObject.name === name), { showObject: false }));
  }
  draw();
  return { update: draw, destroy: viewer.stop };
}

async function restartPod(btn, name) {
  const ok = await confirmDialog({ title: t("pods.restart"), message: t("pods.restartConfirm", { name }), confirmLabel: t("pods.restart") });
  if (!ok) return;
  await busy(btn, async () => {
    await del(`/api/v1/pods/${enc(name)}`);
    toast(t("pods.restarting"));
  });
}
