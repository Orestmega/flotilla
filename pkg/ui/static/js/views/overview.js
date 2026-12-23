// Overview: health at a glance, live usage, things that need attention.
import { post, enc } from "../api.js";
import { h, patch, link, busy, meter, level, parseCPU, parseMem, fmtCPU, fmtMem, toast, avatar, allow, pill } from "../dom.js";
import { icon, shipLoader } from "../icons.js";
import { t } from "../i18n.js";
import { state, appStatus, dsStatus, appPods, appServices, serviceURL, usageOf, problems, machine, ownerHref } from "../state.js";
import { pageHeader, appStatusPill, readyDots, eventsTable, nodeStatusPill, usageText, cpuChart, memChart, metricsNow, serverText } from "./common.js";

const MOST_APPS = 8;
const MOST_PROBLEMS = 6;

export function render(root) {
  const cpu = cpuChart({ label: t("overview.cpuChart") }), mem = memChart({ label: t("overview.memChart") });
  const update = () => {
    const pts = state.metrics.cluster || [], cap = capacity(), now = metricsNow();
    cpu.update(pts.map((p) => [p.t, parseCPU(p.cpu)]), { now, cap: cap.cpu });
    mem.update(pts.map((p) => [p.t, parseMem(p.memory)]), { now, cap: cap.mem });
    patch(root, view(cpu, mem));
  };
  update();
  return { update };
}

/** What all computers that are online have together. */
function capacity() {
  let cpu = 0, mem = 0;
  for (const n of state.nodes) {
    if (n.status.state !== "Ready") continue;
    cpu += parseCPU(machine(n).cpu);
    mem += parseMem(machine(n).memory);
  }
  return { cpu, mem };
}

function view(cpu, mem) {
  const empty = state.deployments.length + state.daemonsets.length + state.cronjobs.length === 0;
  return h("div", null,
    pageHeader(t("overview.title"), t("overview.subtitle"),
      h("a", { class: "btn", href: "#/apps/new", can: ["create", "deployments"] }, icon("sparkles", 15), t("overview.templates")),
      h("a", { class: "btn primary", href: "#/apps/new/blank", can: ["create", "deployments"] }, icon("plus", 15), t("apps.new"))),
    empty ? welcome() : null,
    stats(),
    attention(),
    !empty ? h("div", { class: "grid-2" }, h("div", { class: "card" }, cpu.head, cpu.el), h("div", { class: "card" }, mem.head, mem.el)) : null,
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

function stat(ico, label, href, value, note, foot) {
  return h("a", { class: "stat-card", href }, h("div", { class: "stat-label" }, icon(ico, 14), label),
    h("div", { class: "stat-value" }, value), h("div", { class: "stat-note" }, note), foot);
}

/** A strip with one mark per thing, or an empty track when there is nothing. */
const strip = (marks) => h("div", { class: "strip" }, marks.length ? marks.slice(0, 60).map((cls) => h("i", { class: cls })) : h("i", { class: "off" }));

/** "needs attention: 1 · stopped: 2", or all well. */
function notes(parts, well) {
  const said = parts.filter(([n]) => n).map(([n, key, cls]) => h("span", { class: cls }, t(key, { n })));
  return said.length ? said.flatMap((x, i) => (i ? [" · ", x] : [x])) : well;
}

function stats() {
  const apps = [...state.deployments.map((d) => appStatus(d)), ...state.daemonsets.map((d) => dsStatus(d))];
  const count = (list, s) => list.filter((x) => x === s).length;
  const running = apps.length - count(apps, "stopped"); // a stopped app is not a problem
  const online = state.nodes.filter((n) => n.status.state === "Ready").length;
  const cap = capacity();
  const last = state.metrics.cluster?.at(-1);
  const share = (used, total) => {
    const pct = total ? Math.min(100, (used / total) * 100) : 0;
    return [[Math.round(pct), h("small", null, "%")], pct];
  };
  const [cpu, cpuPct] = share(parseCPU(last?.cpu), cap.cpu), [mem, memPct] = share(parseMem(last?.memory), cap.mem);
  const bar = (pct, tone) => h("div", { class: `bar ${tone}` }, h("div", { class: level(pct), style: { width: `${pct}%` } }));
  return h("div", { class: "stats" },
    stat("apps", t("nav.apps"), "#/apps", [count(apps, "healthy"), h("small", null, ` / ${running}`)],
      notes([[count(apps, "degraded"), "ui.statDegraded", "warn-text"], [count(apps, "updating"), "ui.statUpdating"], [count(apps, "stopped"), "ui.statStopped"]],
        t(running ? "ui.statAppsWell" : "ui.statNoApps")),
      strip(apps.map((s) => ({ healthy: "", updating: "info", degraded: "warn", stopped: "off" })[s]))),
    stat("server", t("nav.nodes"), "#/nodes", [online, h("small", null, ` / ${state.nodes.length}`)],
      notes([[state.nodes.length - online, "ui.statOffline", "bad-text"], [state.nodes.filter((n) => n.spec.unschedulable).length, "ui.statPaused"]], t("ui.statNodesWell")),
      strip(state.nodes.map((n) => (n.status.state !== "Ready" ? "bad" : n.spec.unschedulable ? "warn" : "")))),
    stat("cpu", t("overview.cpuUsed"), "#/nodes", cpu, t("ui.statCPU", { used: fmtCPU(parseCPU(last?.cpu)), total: fmtCPU(cap.cpu) }), bar(cpuPct, "cpu")),
    stat("memory", t("overview.memUsed"), "#/nodes", mem, t("ui.statMem", { used: fmtMem(parseMem(last?.memory)), total: fmtMem(cap.mem) }), bar(memPct, "mem")));
}

const PROBLEM_ICONS = { Node: "server", Pod: "layers", Job: "clock", NotificationChannel: "bell" };

/** Problems, one row each; instances of one app that fail the same way share a row. */
function attention() {
  const groups = new Map();
  for (const p of problems()) {
    const key = p.app ? `${p.app.kind}/${p.app.name}/${p.reason}` : `${p.kind}/${p.name}`;
    groups.set(key, [...(groups.get(key) || []), p]);
  }
  if (!groups.size) return null;
  const rows = [...groups].slice(0, MOST_PROBLEMS).map(([key, list]) => {
    const [p] = list;
    const page = { Node: "nodes", Pod: "pods", Job: "jobs" }[p.kind];
    const href = p.app && list.length > 1 ? ownerHref(p.app) : page ? `#/${page}/${enc(p.name)}` : "#/settings?notify";
    const label = p.kind === "NotificationChannel" ? t("notify.error") : t(`status.${p.kind.toLowerCase()}.${p.reason}`, {}, p.reason);
    return h("a", { class: "attention-row", "data-key": key, href }, icon(PROBLEM_ICONS[p.kind], 15),
      h("b", { class: "clip" }, p.app?.name || p.name, list.length > 1 ? h("span", { class: "faint" }, ` ×${list.length}`) : null),
      pill(label, p.kind === "Pod" && p.reason === "Unschedulable" ? "warn" : "bad"),
      serverText("span", "clip", p.detail || ""), icon("chevronRight", 14));
  });
  return h("div", { class: "card attention" },
    h("div", { class: "attention-head" }, icon("alert", 15), t("overview.attention"), h("span", { class: "badge" }, groups.size)),
    rows,
    groups.size > MOST_PROBLEMS ? h("a", { class: "attention-row", href: "#/pods?problems" }, h("span"), t("ui.moreProblems", { n: groups.size - MOST_PROBLEMS })) : null);
}

function appsCard() {
  const order = { degraded: 0, updating: 1, healthy: 2, stopped: 3 };
  const all = [
    ...state.deployments.map((d) => ({ d, kind: "Deployment", href: `#/apps/${enc(d.metadata.name)}`, want: d.spec.replicas ?? 1, ready: d.status.readyReplicas, status: appStatus(d) })),
    ...state.daemonsets.map((d) => ({ d, kind: "DaemonSet", href: `#/daemonsets/${enc(d.metadata.name)}`, want: d.status.desired, ready: d.status.ready, status: dsStatus(d) })),
  ];
  // with many apps, the ones that need attention come first
  const rows = all.length > MOST_APPS ? [...all].sort((a, b) => order[a.status] - order[b.status]).slice(0, MOST_APPS) : all;
  return h("div", { class: "card" },
    h("div", { class: "card-head" }, h("h3", null, icon("apps", 15), t("nav.apps")), link("#/apps", all.length > rows.length ? t("ui.allOf", { n: all.length }) : t("common.all"), " →")),
    h("table", null, h("tbody", null, rows.map(({ d, kind, href, want, ready }) => {
      const pods = appPods(d.metadata.name, kind);
      const restarts = pods.reduce((a, p) => a + (p.status.restartCount || 0), 0);
      return h("tr", { class: "clickable", "data-key": `${kind}/${d.metadata.name}`, onclick: (e) => { if (!e.target.closest("a")) location.hash = href; } },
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
      const pods = state.pods.filter((p) => p.spec.nodeName === n.metadata.name && !["Succeeded", "Failed"].includes(p.status.phase));
      return h("div", { class: "node-row", "data-key": n.metadata.name },
        h("div", { class: "row" }, h("a", { href: `#/nodes/${enc(n.metadata.name)}`, class: "strong" }, n.metadata.name), nodeStatusPill(n), h("span", { class: "spacer" }), h("span", { class: "faint small" }, t("nodes.podsCount", { n: pods.length }))),
        meter(t("nodes.cpuUsed"), parseCPU(used?.cpu), parseCPU(machine(n).cpu), fmtCPU),
        meter(t("nodes.memUsed"), parseMem(used?.memory), parseMem(machine(n).memory), fmtMem, "mem"));
    }));
}

function recentEvents() {
  return h("div", { class: "card" },
    h("div", { class: "card-head" }, h("h3", null, icon("activity", 15), t("overview.recentEvents")), link("#/events", t("common.all") + " →")),
    eventsTable(state.events.slice(-7), { compact: true }));
}
