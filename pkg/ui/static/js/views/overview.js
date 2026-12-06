// Overview: health at a glance, things that need attention, quick start.
import { post } from "../api.js";
import { h, mount, link, busy, meter, parseCPU, parseMem, fmtCPU, fmtMem, toast } from "../dom.js";
import { t } from "../i18n.js";
import { state, appStatus, appPods, podStatus, podProblem, appServices, serviceURL, podApp } from "../state.js";
import { pageHeader, appStatusPill, readyDots, eventsTable, nodeStatusPill } from "./common.js";

export function render(root) {
  const update = () => mount(root, view());
  update();
  return { update };
}

function view() {
  const deps = state.deployments;
  return h("div", null,
    pageHeader(t("overview.title"), t("overview.subtitle"), h("a", { class: "btn primary", href: "#/apps/new" }, "+ " + t("apps.new"))),
    deps.length === 0 ? welcome() : null,
    stats(),
    attention(),
    deps.length ? appsCard() : null,
    h("div", { class: "grid-2" }, nodesCard(), recentEvents()));
}

function welcome() {
  const demoBtn = state.info.demo ? h("button", {
    class: "btn primary big",
    onclick: (e) => busy(e.currentTarget, async () => {
      const res = await post("/api/v1/demo");
      toast(t("overview.demoStarted", { port: res.port }));
      location.hash = "#/apps/demo";
    }),
  }, "▶ " + t("overview.launchDemo")) : null;
  return h("div", { class: "card welcome" },
    h("h2", null, t("overview.welcomeTitle")),
    h("p", null, t("overview.welcomeText")),
    h("ol", { class: "steps" },
      h("li", null, t("overview.step1")),
      h("li", null, t("overview.step2")),
      h("li", null, t("overview.step3"))),
    h("div", { class: "row" }, demoBtn, h("a", { class: "btn big", href: "#/apps/new" }, t("overview.createOwn"))));
}

function stat(value, label, href, cls = "") {
  return h("a", { class: `stat-card ${cls}`, href }, h("div", { class: "stat-value" }, value), h("div", { class: "muted" }, label));
}

function stats() {
  const healthy = state.deployments.filter((d) => appStatus(d) === "healthy").length;
  const readyPods = state.pods.filter((p) => p.status.phase === "Running" && p.status.ready).length;
  const readyNodes = state.nodes.filter((n) => n.status.state === "Ready").length;
  return h("div", { class: "stats" },
    stat(`${healthy}/${state.deployments.length}`, t("overview.appsHealthy"), "#/apps", healthy < state.deployments.length ? "warn" : ""),
    stat(`${readyPods}/${state.pods.length}`, t("overview.podsReady"), "#/pods"),
    stat(`${readyNodes}/${state.nodes.length}`, t("overview.nodesReady"), "#/nodes", readyNodes < state.nodes.length ? "bad" : ""),
    stat(state.services.length, t("overview.services"), "#/services"));
}

function attention() {
  const items = [];
  for (const n of state.nodes) {
    if (n.status.state !== "Ready") items.push([t("overview.nodeDown", { name: n.metadata.name }), `#/nodes/${n.metadata.name}`]);
  }
  for (const p of state.pods) {
    if (podProblem(p)) {
      const app = podApp(p);
      items.push([t("overview.podProblem", { name: p.metadata.name, status: t("status.pod." + podStatus(p), {}, podStatus(p)), app: app || "—" }) + (p.status.message ? ` — ${p.status.message}` : ""), `#/pods/${p.metadata.name}`]);
    }
  }
  if (!items.length) return null;
  return h("div", { class: "card attention" },
    h("h3", null, "⚠ " + t("overview.attention")),
    h("ul", null, items.map(([text, href]) => h("li", null, link(href, text)))));
}

function appsCard() {
  return h("div", { class: "card" },
    h("div", { class: "card-head" }, h("h3", null, t("nav.apps")), link("#/apps", t("common.all") + " →")),
    h("table", null, h("tbody", null, state.deployments.map((d) => {
      const want = d.spec.replicas ?? 1;
      const svcs = appServices(d);
      return h("tr", null,
        h("td", null, h("a", { href: `#/apps/${d.metadata.name}`, class: "strong" }, d.metadata.name)),
        h("td", null, appStatusPill(d)),
        h("td", null, `${d.status.readyReplicas}/${want} `, readyDots(d.status.readyReplicas, want)),
        h("td", null, svcs.flatMap((s) => s.spec.ports.map((p) => h("a", { href: serviceURL(p.port), target: "_blank", rel: "noopener", class: "ext" }, `:${p.port}`)))),
        h("td", { class: "muted right" }, appPods(d.metadata.name).reduce((a, p) => a + (p.status.restartCount || 0), 0) ? t("overview.restarts", { n: appPods(d.metadata.name).reduce((a, p) => a + (p.status.restartCount || 0), 0) }) : ""));
    }))));
}

function nodesCard() {
  return h("div", { class: "card" },
    h("div", { class: "card-head" }, h("h3", null, t("nav.nodes")), link("#/nodes", t("common.all") + " →")),
    state.nodes.length === 0 ? h("p", { class: "muted" }, t("nodes.none")) : state.nodes.map((n) => {
      const pods = state.pods.filter((p) => p.spec.nodeName === n.metadata.name && !["Succeeded", "Failed"].includes(p.status.phase));
      const cpu = pods.reduce((a, p) => a + parseCPU(p.spec.resources?.requests?.cpu), 0);
      const mem = pods.reduce((a, p) => a + parseMem(p.spec.resources?.requests?.memory), 0);
      return h("div", { class: "node-row" },
        h("div", { class: "row" }, h("a", { href: `#/nodes/${n.metadata.name}`, class: "strong" }, n.metadata.name), nodeStatusPill(n), h("span", { class: "muted small" }, t("nodes.podsCount", { n: pods.length }))),
        meter(t("nodes.cpuReserved"), cpu, parseCPU(n.status.capacity.cpu), fmtCPU),
        meter(t("nodes.memReserved"), mem, parseMem(n.status.capacity.memory), fmtMem));
    }));
}

function recentEvents() {
  return h("div", { class: "card" },
    h("div", { class: "card-head" }, h("h3", null, t("overview.recentEvents")), link("#/events", t("common.all") + " →")),
    eventsTable(state.events.slice(-8), { compact: true }));
}

