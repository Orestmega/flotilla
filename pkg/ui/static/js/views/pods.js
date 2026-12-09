// Instances (pods): list and detail with live logs and usage charts.
import { del, enc } from "../api.js";
import { h, mount, patch, age, dateTime, busy, toast, confirmDialog, infoGrid, emptyState, iconButton, allow, parseCPU, parseMem } from "../dom.js";
import { icon } from "../icons.js";
import { t } from "../i18n.js";
import { state, pod, podOwner, podStatus, podProblem, podUsage, projOf, usageOf } from "../state.js";
import { pageHeader, breadcrumb, podStatusPill, podOwnerLink, eventsTable, logViewer, openLogs, metricsCard, usageText, totalsBar } from "./common.js";

export function renderList(root) {
  let query = "", filter = "all", nodeFilter = "";
  const body = h("div");
  const nodeSelect = h("select", { onchange: (e) => { nodeFilter = e.target.value; draw(); } });
  mount(root,
    pageHeader(t("nav.pods"), t("pods.subtitle")),
    h("div", { class: "toolbar" },
      h("input", { type: "search", class: "search", placeholder: t("common.search"), oninput: (e) => { query = e.target.value.toLowerCase(); draw(); } }),
      h("select", { onchange: (e) => { filter = e.target.value; draw(); } },
        [["all", t("pods.filterAll")], ["running", t("pods.filterRunning")], ["problems", t("pods.filterProblems")], ["pending", t("pods.filterPending")], ["finished", t("pods.filterFinished")]]
          .map(([v, l]) => h("option", { value: v }, l))),
      nodeSelect),
    body);

  function draw() {
    patch(nodeSelect, h("option", { value: "" }, t("pods.allNodes")),
      state.nodes.map((n) => h("option", { value: n.metadata.name, selected: n.metadata.name === nodeFilter }, n.metadata.name)));
    const pods = state.pods.filter((p) => {
      const s = podStatus(p);
      if (query && !p.metadata.name.toLowerCase().includes(query) && !(podOwner(p)?.name || "").includes(query)) return false;
      if (nodeFilter && p.spec.nodeName !== nodeFilter) return false;
      if (filter === "running") return s === "Running";
      if (filter === "problems") return podProblem(p) || (s === "Running" && !p.status.ready);
      if (filter === "pending") return ["Pending", "Unschedulable", "Preparing"].includes(s);
      if (filter === "finished") return ["Succeeded", "Failed"].includes(s);
      return true;
    });
    if (!state.pods.length) return patch(body, emptyState("layers", t("pods.empty"), t("pods.emptyHint")));
    patch(body, totalsBar(t("totals.instances", { n: pods.length }), usageOf(pods, parseCPU, parseMem)), h("div", { class: "table-wrap" }, h("table", null,
      h("thead", null, h("tr", null, ["pods.name", "pods.app", "pods.status", "metrics.usage", "pods.restarts", "pods.node", "pods.age", ""].map((k) => h("th", null, k ? t(k) : "")))),
      h("tbody", null, pods.map((p) => h("tr", null,
        h("td", { class: "mono" }, h("a", { href: `#/pods/${enc(p.metadata.name)}` }, p.metadata.name)),
        h("td", null, podOwnerLink(p)),
        h("td", null, podStatusPill(p)),
        h("td", null, usageText(podUsage(p.metadata.name))),
        h("td", null, p.status.restartCount || 0),
        h("td", null, p.spec.nodeName ? h("a", { href: `#/nodes/${enc(p.spec.nodeName)}` }, p.spec.nodeName) : h("span", { class: "faint" }, t("pods.waiting"))),
        h("td", { class: "faint nowrap" }, age(p.metadata.creationTimestamp)),
        h("td", { class: "right nowrap" },
          iconButton("terminal", "", () => openLogs(p.metadata.name), "small icon-only"),
          allow("delete", "pods", projOf(p)) && iconButton("refresh", "", (e) => restartPod(e.currentTarget, p.metadata.name), "small icon-only"))))))));
  }
  draw();
  return { update: draw };
}

export function renderDetail(root, { name }) {
  const info = h("div");
  const events = h("div", { class: "card" });
  const viewer = logViewer(name);
  const header = h("div");
  const metrics = metricsCard(t("metrics.podUsage"), `/api/v1/metrics/pods/${enc(name)}`);

  mount(root,
    breadcrumb(h("a", { href: "#/pods" }, t("nav.pods")), name),
    header, info, metrics.el,
    h("div", { class: "card" }, h("h3", null, icon("terminal", 15), t("pods.logs")), viewer.el),
    h("h3", { class: "section-title" }, t("apps.tabEvents")), events);

  function draw() {
    const p = pod(name);
    if (!p) {
      patch(header, pageHeader(name, t("pods.gone")));
      patch(info);
      return;
    }
    patch(header, pageHeader([h("h1", { class: "mono" }, name), podStatusPill(p)], null,
      allow("delete", "pods", projOf(p)) && iconButton("refresh", t("pods.restart"), (e) => restartPod(e.currentTarget, name))));
    const s = p.status;
    const lim = p.spec.resources?.limits?.memory;
    patch(info, h("div", { class: "card" }, infoGrid([
      [t("pods.app"), podOwnerLink(p)],
      [t("pods.node"), p.spec.nodeName ? h("a", { href: `#/nodes/${enc(p.spec.nodeName)}` }, p.spec.nodeName) : t("pods.waiting")],
      [t("pods.status"), [podStatusPill(p), s.message ? h("div", { class: "faint small" }, s.message) : null]],
      [t("metrics.usage"), [usageText(podUsage(name)), lim ? h("span", { class: "faint small" }, ` · ${t("form.limit")} ${lim}`) : null]],
      [t("pods.address"), Object.entries(s.ports || {}).map(([k, port]) => h("div", { class: "mono" }, `${k}: ${s.hostIP}:${port}`))],
      [t("pods.pid"), s.pid || "—"],
      [t("pods.started"), s.startedAt ? `${dateTime(s.startedAt)} (${age(s.startedAt)})` : "—"],
      [t("pods.restarts"), s.restartCount || 0],
      [t("pods.lastExit"), s.lastExitCode ?? "—"],
    ])));
    patch(events, eventsTable(state.events.filter((e) => e.involvedObject.name === name), { showObject: false, compact: true }));
  }
  draw();
  return { update: draw, destroy: () => { viewer.stop(); metrics.stop(); } };
}

async function restartPod(btn, name) {
  const ok = await confirmDialog({ title: t("pods.restart"), message: t("pods.restartConfirm", { name }), confirmLabel: t("pods.restart") });
  if (!ok) return;
  await busy(btn, async () => {
    await del(`/api/v1/pods/${enc(name)}`);
    toast(t("pods.restarting"));
  });
}
