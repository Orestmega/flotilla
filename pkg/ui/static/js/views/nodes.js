// Computers (nodes): list and detail with live usage.
import { enc } from "../api.js";
import { h, mount, patch, age, dateTime, meter, parseCPU, parseMem, fmtCPU, fmtMem, infoGrid, emptyState, pill } from "../dom.js";
import { icon } from "../icons.js";
import { t } from "../i18n.js";
import { state, node, podUsage } from "../state.js";
import { pageHeader, breadcrumb, nodeStatusPill, podStatusPill, podOwnerLink, eventsTable, metricsCard, usageText } from "./common.js";

function usage(n) {
  const pods = state.all.pods.filter((p) => p.spec.nodeName === n.metadata.name && !["Succeeded", "Failed"].includes(p.status.phase));
  return {
    pods,
    cpu: pods.reduce((a, p) => a + parseCPU(p.spec.resources?.requests?.cpu), 0),
    mem: pods.reduce((a, p) => a + parseMem(p.spec.resources?.requests?.memory), 0),
    used: state.metrics.nodes?.[n.metadata.name],
  };
}

function nodeCard(n) {
  const u = usage(n);
  const capCPU = parseCPU(n.status.capacity.cpu), capMem = parseMem(n.status.capacity.memory);
  return h("a", { class: `card node-card ${n.status.state !== "Ready" ? "down" : ""}`, href: `#/nodes/${enc(n.metadata.name)}` },
    h("div", { class: "card-head" }, h("span", { class: "row strong" }, icon("server", 16), n.metadata.name), nodeStatusPill(n)),
    meter(t("nodes.cpuUsed"), u.used ? parseCPU(u.used.cpu) : 0, capCPU, fmtCPU),
    meter(t("nodes.memUsed"), u.used ? parseMem(u.used.memory) : 0, capMem, fmtMem),
    h("div", { class: "faint small", style: { marginTop: "10px" } }, t("nodes.podsCount", { n: u.pods.length }), " · ", `${n.status.os}/${n.status.arch}`, " · ", t("nodes.heartbeat", { age: age(n.status.lastHeartbeat) })),
    Object.keys(n.metadata.labels || {}).length ? h("div", { class: "labels" }, Object.entries(n.metadata.labels).map(([k, v]) => h("span", { class: "label" }, `${k}=${v}`))) : null);
}

export function renderList(root) {
  function draw() {
    patch(root,
      pageHeader(t("nav.nodes"), t("nodes.subtitle"), h("a", { class: "btn", href: "#/settings" }, icon("plus", 15), t("nodes.add"))),
      state.nodes.length ? h("div", { class: "cards" }, state.nodes.map(nodeCard)) : emptyState("server", t("nodes.none")),
      h("div", { class: "card", style: { borderStyle: "dashed", background: "transparent" } }, h("h3", null, icon("sparkles", 15), t("nodes.aboutTitle")), h("p", { class: "muted", style: { margin: 0 } }, t("nodes.aboutText"))));
  }
  draw();
  return { update: draw };
}

export function renderDetail(root, { name }) {
  const metrics = metricsCard(t("metrics.nodeUsage"), `/api/v1/metrics/nodes/${enc(name)}`);
  function draw() {
    const n = node(name);
    if (!n) return patch(root, breadcrumb(h("a", { href: "#/nodes" }, t("nav.nodes")), name), emptyState("server", t("nodes.notFound")));
    const u = usage(n);
    const capCPU = parseCPU(n.status.capacity.cpu), capMem = parseMem(n.status.capacity.memory);
    patch(root,
      breadcrumb(h("a", { href: "#/nodes" }, t("nav.nodes")), name),
      pageHeader([icon("server", 22), h("h1", null, name), nodeStatusPill(n)], null),
      h("div", { class: "grid-2" },
        h("div", { class: "card" }, h("h3", null, icon("cpu", 15), t("nodes.resources")),
          meter(t("nodes.cpuUsed"), u.used ? parseCPU(u.used.cpu) : 0, capCPU, fmtCPU),
          meter(t("nodes.memUsed"), u.used ? parseMem(u.used.memory) : 0, capMem, fmtMem),
          meter(t("nodes.cpuReserved"), u.cpu, capCPU, fmtCPU),
          meter(t("nodes.memReserved"), u.mem, capMem, fmtMem),
          h("p", { class: "hint" }, t("nodes.reservedHint"))),
        h("div", { class: "card" }, infoGrid([
          [t("nodes.state"), [nodeStatusPill(n), n.status.message ? h("div", { class: "faint small" }, n.status.message) : null]],
          [t("nodes.lastHeartbeat"), `${age(n.status.lastHeartbeat)} (${dateTime(n.status.lastHeartbeat)})`],
          [t("nodes.ip"), n.status.hostIP],
          [t("nodes.system"), `${n.status.os}/${n.status.arch}`],
          [t("nodes.agentVersion"), n.status.agentVersion],
          [t("nodes.labels"), Object.keys(n.metadata.labels || {}).length ? Object.entries(n.metadata.labels).map(([k, v]) => pill(`${k}=${v}`, "muted plain")) : "—"],
          [t("nodes.joined"), dateTime(n.metadata.creationTimestamp)],
        ]))),
      metrics.el,
      h("div", { class: "card" }, h("h3", null, icon("layers", 15), t("nodes.instances", { n: u.pods.length })),
        u.pods.length ? h("table", null,
          h("thead", null, h("tr", null, ["pods.name", "pods.app", "pods.status", "metrics.usage", "form.cpu", "form.memory"].map((k) => h("th", null, t(k))))),
          h("tbody", null, u.pods.map((p) => h("tr", null,
            h("td", { class: "mono" }, h("a", { href: `#/pods/${enc(p.metadata.name)}` }, p.metadata.name)),
            h("td", null, podOwnerLink(p)),
            h("td", null, podStatusPill(p)),
            h("td", null, usageText(podUsage(p.metadata.name))),
            h("td", { class: "mono" }, p.spec.resources?.requests?.cpu || "—"),
            h("td", { class: "mono" }, p.spec.resources?.requests?.memory || "—"))))) : h("p", { class: "muted" }, t("nodes.noInstances"))),
      h("h3", { class: "section-title" }, t("apps.tabEvents")),
      h("div", { class: "card" }, eventsTable(state.events.filter((e) => e.involvedObject.name === name), { showObject: false, compact: true })));
  }
  draw();
  return { update: draw, destroy: metrics.stop };
}
