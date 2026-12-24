// Instances (pods): list and detail with live logs and usage charts.
import { del, enc } from "../api.js";
import { h, mount, patch, age, dateTime, busy, toast, confirmDialog, infoGrid, emptyState, iconButton, allow, parseCPU, parseMem, fmtMem } from "../dom.js";
import { icon } from "../icons.js";
import { t } from "../i18n.js";
import { state, pod, podOwner, podStatus, podProblem, podUsage, projOf, usageOf } from "../state.js";
import {
  pageHeader, breadcrumb, podStatusPill, podOwnerLink, eventsTable, logViewer, openLogs, metricsCard, usageText, totals, urlTab, noMatches, moreRows, notThere, serverText,
} from "./common.js";

export function renderList(root) {
  const filters = [["all", "pods.filterAll"], ["running", "pods.filterRunning"], ["problems", "pods.filterProblems"], ["pending", "pods.filterPending"], ["finished", "pods.filterFinished"]];
  let query = "", nodeFilter = "";
  let limit = 100; // drawing hundreds of rows at once makes the page stutter
  let filter = filters.some(([v]) => v === urlTab()) ? urlTab() : "all"; // e.g. #/pods?problems
  const body = h("div");
  const search = h("input", { type: "search", class: "search", placeholder: t("common.search"), "aria-label": t("common.search"), oninput: (e) => { query = e.target.value.trim().toLowerCase(); draw(); } });
  const stateSelect = h("select", { "aria-label": t("pods.status"), onchange: (e) => { filter = e.target.value; draw(); } },
    filters.map(([v, l]) => h("option", { value: v, selected: v === filter }, t(l))));
  const nodeSelect = h("select", { "aria-label": t("pods.node"), onchange: (e) => { nodeFilter = e.target.value; draw(); } });
  const sum = h("div", { class: "totals" });
  const toolbar = h("div", { class: "toolbar" }, search, stateSelect, nodeSelect, sum);
  mount(root, pageHeader(t("nav.pods"), t("pods.subtitle")), toolbar, body);
  const reset = () => { search.value = query = nodeSelect.value = nodeFilter = ""; stateSelect.value = filter = "all"; draw(); };

  function draw() {
    toolbar.classList.toggle("hidden", !state.pods.length);
    if (!state.pods.length) return patch(body, emptyState("layers", t("pods.empty"), t("pods.emptyHint"), h("a", { class: "btn primary", href: "#/apps" }, t("ui.toApps"))));
    patch(nodeSelect, h("option", { value: "" }, t("pods.allNodes")),
      state.nodes.map((n) => h("option", { value: n.metadata.name, selected: n.metadata.name === nodeFilter }, n.metadata.name)));
    const pods = state.pods.filter((p) => {
      const s = podStatus(p);
      if (query && !p.metadata.name.toLowerCase().includes(query) && !(podOwner(p)?.name || "").includes(query)) return false;
      if (nodeFilter && p.spec.nodeName !== nodeFilter) return false;
      if (filter === "running") return s === "Running";
      if (filter === "problems") return podProblem(p) || s === "Starting";
      if (filter === "pending") return ["Pending", "Unschedulable", "Preparing", "Starting"].includes(s);
      if (filter === "finished") return ["Succeeded", "Failed"].includes(s);
      return true;
    });
    patch(sum, totals(t("totals.instances", { n: pods.length }), usageOf(pods, parseCPU, parseMem)));
    if (!pods.length) return patch(body, noMatches(reset));
    return patch(body, h("div", { class: "table-wrap" }, h("table", null,
      h("thead", null, h("tr", null, ["pods.name", "pods.app", "pods.status", "metrics.usage", "pods.restarts", "pods.node", "pods.age", ""].map((k) => h("th", null, k ? t(k) : "")))),
      h("tbody", null, pods.slice(0, limit).map((p) => h("tr", { "data-key": p.metadata.name },
        h("td", { class: "mono give" }, h("a", { href: `#/pods/${enc(p.metadata.name)}`, class: "clip" }, p.metadata.name)),
        h("td", { class: "give less" }, h("span", { class: "clip" }, podOwnerLink(p))),
        h("td", null, podStatusPill(p)),
        h("td", null, usageText(podUsage(p.metadata.name))),
        h("td", null, p.status.restartCount || h("span", { class: "faint" }, "0")),
        h("td", null, p.spec.nodeName ? h("a", { href: `#/nodes/${enc(p.spec.nodeName)}` }, p.spec.nodeName) : h("span", { class: "faint" }, t("pods.waiting"))),
        h("td", { class: "faint nowrap" }, age(p.metadata.creationTimestamp)),
        h("td", null, h("div", { class: "row-actions" },
          iconButton("terminal", t("pods.logs"), () => openLogs(p.metadata.name), "small icon-only"),
          allow("delete", "pods", projOf(p)) && iconButton("refresh", t("pods.restart"), (e) => restartPod(e.currentTarget, p.metadata.name), "small icon-only")))))))),
      moreRows(pods.length - limit, () => { limit = Infinity; draw(); }));
  }
  draw();
  return { update: draw };
}

export function renderDetail(root, { name }) {
  const viewer = logViewer(name);
  const metrics = metricsCard(t("metrics.podUsage"), `/api/v1/metrics/pods/${enc(name)}`);
  const logs = h("div", { class: "card" }, h("h3", null, icon("terminal", 15), t("pods.logs")), viewer.el);
  logs._keep = true;
  const crumbs = () => breadcrumb(h("a", { href: "#/pods" }, t("nav.pods")), name);
  const opened = performance.now();
  let last = null; // the instance as it was last seen: its log is still worth reading after it is gone

  function draw() {
    const p = pod(name);
    if (!p && !last) return patch(root, crumbs(), notThere("layers", t("pods.gone"), opened, draw, "#/pods"));
    last = p || last;
    const s = last.status;
    const lim = last.spec.resources?.limits?.memory;
    const ports = Object.entries(s.ports || {});
    const wrong = podProblem(last), said = wrong?.detail || s.message;
    return patch(root,
      crumbs(),
      pageHeader([h("h1", null, name), p ? podStatusPill(p) : null], p ? null : t("pods.gone"),
        p && allow("delete", "pods", projOf(p)) && iconButton("refresh", t("pods.restart"), (e) => restartPod(e.currentTarget, name))),
      h("div", { class: "grid-2" },
        h("div", { class: "card" }, infoGrid([
          [t("pods.app"), podOwnerLink(last)],
          [t("pods.node"), last.spec.nodeName ? h("a", { href: `#/nodes/${enc(last.spec.nodeName)}` }, last.spec.nodeName) : t("pods.waiting")],
          [t("pods.address"), ports.length ? ports.map(([k, port]) => h("div", { class: "mono" }, `${k}: ${s.hostIP}:${port}`)) : null],
          [t("pods.started"), s.startedAt ? `${dateTime(s.startedAt)} (${age(s.startedAt)})` : null],
          said ? [t("pods.status"), serverText("span", wrong ? "bad-text" : "", said)] : null,
        ])),
        h("div", { class: "card" }, infoGrid([
          [t("metrics.usage"), p ? [usageText(podUsage(name)), lim ? h("span", { class: "faint small" }, ` · ${t("form.limit")} ${fmtMem(parseMem(lim))}`) : null] : null],
          [t("pods.restarts"), String(s.restartCount || 0)],
          [t("pods.lastExit"), s.lastExitCode ?? null],
          [t("pods.pid"), s.pid ? h("span", { class: "mono" }, s.pid) : null],
        ]))),
      metrics.el, logs,
      h("div", { class: "card" }, h("h3", null, icon("activity", 15), t("apps.tabEvents")),
        eventsTable(state.events.filter((e) => e.involvedObject.name === name), { showObject: false, compact: true })));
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
