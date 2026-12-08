// Overview: health at a glance, live usage, things that need attention.
import { post } from "../api.js";
import { h, mount, patch, link, busy, meter, parseCPU, parseMem, fmtCPU, fmtMem, toast, avatar, allow } from "../dom.js";
import { icon, shipLoader } from "../icons.js";
import { areaChart, sparkline } from "../charts.js";
import { t } from "../i18n.js";
import { state, appStatus, dsStatus, appPods, podStatus, podProblem, appServices, serviceURL, podOwner, usageOf } from "../state.js";
import { pageHeader, appStatusPill, readyDots, eventsTable, nodeStatusPill, usageText } from "./common.js";

export function render(root) {
  const update = () => patch(root, view());
  update();
  return { update };
}

function capacity() {
  let cpu = 0, mem = 0;
  for (const n of state.nodes) {
    if (n.status.state !== "Ready") continue;
    cpu += parseCPU(n.status.capacity.cpu);
    mem += parseMem(n.status.capacity.memory);
  }
  return { cpu, mem };
}

function view() {
  const empty = state.deployments.length + state.daemonsets.length + state.cronjobs.length === 0;
  return h("div", null,
    pageHeader(t("overview.title"), t("overview.subtitle"),
      h("a", { class: "btn", href: "#/apps/new", can: ["create", "deployments"] }, icon("sparkles", 15), t("overview.templates")),
      h("a", { class: "btn primary", href: "#/apps/new/blank", can: ["create", "deployments"] }, icon("plus", 15), t("apps.new"))),
    empty ? welcome() : null,
    stats(),
    attention(),
    !empty ? clusterChart() : null,
    !empty ? appsCard() : null,
    h("div", { class: "grid-2" }, nodesCard(), recentEvents()));
}

function welcome() {
  const demoBtn = state.info.demo && allow("create", "deployments", "") ? h("button", {
    class: "btn primary big",
    onclick: (e) => busy(e.currentTarget, async () => {
      const res = await post("/api/v1/demo");
      toast(t("overview.demoStarted", { port: res.port }));
      location.hash = "#/apps/demo";
    }),
  }, icon("play", 15), t("overview.launchDemo")) : null;
  return h("div", { class: "hero" },
    shipLoader(),
    h("h2", null, t("overview.welcomeTitle")),
    h("p", null, t("overview.welcomeText")),
    h("ol", { class: "steps" }, h("li", null, t("overview.step1")), h("li", null, t("overview.step2")), h("li", null, t("overview.step3"))),
    h("div", { class: "row" }, demoBtn, h("a", { class: "btn big", href: "#/apps/new", can: ["create", "deployments"] }, icon("sparkles", 15), t("overview.createOwn"))));
}

function clusterSeries() {
  const pts = state.metrics.cluster || [];
  return { cpu: pts.map((p) => [p.t, parseCPU(p.cpu)]), mem: pts.map((p) => [p.t, parseMem(p.memory)]) };
}

function stat(ico, label, value, href, extra, cls = "") {
  return h("a", { class: `stat-card ${cls}`, href }, h("div", { class: "stat-label" }, icon(ico, 14), label), h("div", { class: "stat-value" }, value), extra);
}

function stats() {
  const workloads = [...state.deployments.map((d) => appStatus(d)), ...state.daemonsets.map((d) => dsStatus(d))];
  const healthy = workloads.filter((s) => s === "healthy").length;
  const readyNodes = state.nodes.filter((n) => n.status.state === "Ready").length;
  const cap = capacity();
  const s = clusterSeries();
  const lastCPU = s.cpu.length ? s.cpu[s.cpu.length - 1][1] : 0;
  const lastMem = s.mem.length ? s.mem[s.mem.length - 1][1] : 0;
  const pct = (v, total) => (total ? Math.round((v / total) * 100) : 0);
  return h("div", { class: "stats" },
    stat("apps", t("overview.appsHealthy"), [healthy, h("small", null, ` / ${workloads.length}`)], "#/apps", null, healthy < workloads.length ? "warn" : ""),
    stat("server", t("overview.nodesReady"), [readyNodes, h("small", null, ` / ${state.nodes.length}`)], "#/nodes", null, readyNodes < state.nodes.length ? "bad" : ""),
    stat("cpu", t("overview.cpuUsed"), [pct(lastCPU, cap.cpu), h("small", null, "%")], "#/nodes", sparkline(s.cpu.slice(-60).map((p) => p[1]), "#3b82f6", 140, 22)),
    stat("memory", t("overview.memUsed"), [pct(lastMem, cap.mem), h("small", null, "%")], "#/nodes", sparkline(s.mem.slice(-60).map((p) => p[1]), "#a78bfa", 140, 22)));
}

function attention() {
  const items = [];
  for (const n of state.nodes) {
    if (n.status.state !== "Ready") items.push([t("overview.nodeDown", { name: n.metadata.name }), `#/nodes/${n.metadata.name}`]);
  }
  for (const p of state.pods) {
    if (podProblem(p)) {
      const o = podOwner(p);
      items.push([t("overview.podProblem", { name: p.metadata.name, status: t("status.pod." + podStatus(p), {}, podStatus(p)), app: o?.name || "—" }) + (p.status.message ? ` — ${p.status.message}` : ""), `#/pods/${p.metadata.name}`]);
    }
  }
  for (const j of state.jobs) {
    if (j.status.phase === "Failed") items.push([t("overview.jobFailed", { name: j.metadata.name }), `#/jobs/${j.metadata.name}`]);
  }
  if (!items.length) return null;
  return h("div", { class: "banner warn" },
    h("div", { class: "row strong" }, icon("alert", 16), t("overview.attention")),
    h("div", { class: "col" }, items.slice(0, 8).map(([text, href]) => link(href, text))));
}

function clusterChart() {
  const s = clusterSeries();
  const cap = capacity();
  return h("div", { class: "grid-2" },
    h("div", { class: "card" },
      h("div", { class: "card-head" }, h("h3", null, icon("cpu", 15), t("overview.cpuChart")), h("span", { class: "faint small" }, `${fmtCPU(cap.cpu)} ${t("overview.cores")}`)),
      areaChart({ series: [{ label: "CPU", color: "#3b82f6", points: s.cpu }], format: (v) => fmtCPU(Math.round(v)), max: cap.cpu || undefined, empty: t("metrics.waiting") })),
    h("div", { class: "card" },
      h("div", { class: "card-head" }, h("h3", null, icon("memory", 15), t("overview.memChart")), h("span", { class: "faint small" }, fmtMem(cap.mem))),
      areaChart({ series: [{ label: t("metrics.memory"), color: "#a78bfa", points: s.mem }], format: (v) => fmtMem(v), max: cap.mem || undefined, empty: t("metrics.waiting") })));
}

function appsCard() {
  const rows = [
    ...state.deployments.map((d) => ({ d, kind: "Deployment", href: `#/apps/${d.metadata.name}`, want: d.spec.replicas ?? 1, ready: d.status.readyReplicas })),
    ...state.daemonsets.map((d) => ({ d, kind: "DaemonSet", href: `#/daemonsets/${d.metadata.name}`, want: d.status.desired, ready: d.status.ready })),
  ];
  return h("div", { class: "card flush" },
    h("div", { class: "card-head", style: { padding: "16px 20px 0" } }, h("h3", null, icon("apps", 15), t("nav.apps")), link("#/apps", t("common.all") + " →")),
    h("table", null, h("tbody", null, rows.map(({ d, kind, href, want, ready }) => {
      const pods = appPods(d.metadata.name, kind);
      const restarts = pods.reduce((a, p) => a + (p.status.restartCount || 0), 0);
      return h("tr", { class: "clickable", onclick: (e) => { if (!e.target.closest("a")) location.hash = href; } },
        h("td", null, h("div", { class: "name-cell" }, avatar(d.metadata.name), h("a", { href, class: "strong" }, d.metadata.name), kind === "DaemonSet" ? h("span", { class: "tag" }, t("apps.everyNode")) : null)),
        h("td", null, appStatusPill(d, kind)),
        h("td", { class: "nowrap" }, `${ready}/${want} `, readyDots(ready, want)),
        h("td", null, usageText(usageOf(pods, parseCPU, parseMem))),
        h("td", null, kind === "Deployment" ? appServices(d).flatMap((s) => s.spec.ports.map((p) => h("a", { href: serviceURL(p.port), target: "_blank", rel: "noopener", class: "ext" }, `:${p.port}`, icon("external", 12)))) : null),
        h("td", { class: "faint right small nowrap" }, restarts ? t("overview.restarts", { n: restarts }) : ""));
    }))));
}

function nodesCard() {
  return h("div", { class: "card" },
    h("div", { class: "card-head" }, h("h3", null, icon("server", 15), t("nav.nodes")), link("#/nodes", t("common.all") + " →")),
    state.nodes.length === 0 ? h("p", { class: "muted" }, t("nodes.none")) : state.nodes.map((n) => {
      const used = state.metrics.nodes?.[n.metadata.name];
      const capCPU = parseCPU(n.status.capacity.cpu), capMem = parseMem(n.status.capacity.memory);
      const pods = state.pods.filter((p) => p.spec.nodeName === n.metadata.name && !["Succeeded", "Failed"].includes(p.status.phase));
      return h("div", { class: "node-row" },
        h("div", { class: "row" }, h("a", { href: `#/nodes/${n.metadata.name}`, class: "strong" }, n.metadata.name), nodeStatusPill(n), h("span", { class: "spacer" }), h("span", { class: "faint small" }, t("nodes.podsCount", { n: pods.length }))),
        meter(t("nodes.cpuUsed"), used ? parseCPU(used.cpu) : 0, capCPU, fmtCPU),
        meter(t("nodes.memUsed"), used ? parseMem(used.memory) : 0, capMem, fmtMem));
    }));
}

function recentEvents() {
  return h("div", { class: "card" },
    h("div", { class: "card-head" }, h("h3", null, icon("activity", 15), t("overview.recentEvents")), link("#/events", t("common.all") + " →")),
    eventsTable(state.events.slice(-7), { compact: true }));
}
