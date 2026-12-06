// Computers (nodes): list and detail.
import { enc } from "../api.js";
import { h, mount, age, dateTime, meter, parseCPU, parseMem, fmtCPU, fmtMem, infoGrid, empty, pill } from "../dom.js";
import { t } from "../i18n.js";
import { state, node } from "../state.js";
import { pageHeader, breadcrumb, nodeStatusPill, podStatusPill, podAppLink, eventsTable } from "./common.js";

function usage(n) {
  const pods = state.pods.filter((p) => p.spec.nodeName === n.metadata.name && !["Succeeded", "Failed"].includes(p.status.phase));
  return {
    pods,
    cpu: pods.reduce((a, p) => a + parseCPU(p.spec.resources?.requests?.cpu), 0),
    mem: pods.reduce((a, p) => a + parseMem(p.spec.resources?.requests?.memory), 0),
  };
}

function nodeCard(n) {
  const u = usage(n);
  return h("a", { class: `card node-card ${n.status.state !== "Ready" ? "down" : ""}`, href: `#/nodes/${enc(n.metadata.name)}` },
    h("div", { class: "card-head" }, h("span", { class: "strong mono" }, n.metadata.name), nodeStatusPill(n)),
    meter(t("nodes.cpuReserved"), u.cpu, parseCPU(n.status.capacity.cpu), fmtCPU),
    meter(t("nodes.memReserved"), u.mem, parseMem(n.status.capacity.memory), fmtMem),
    h("div", { class: "muted small" }, t("nodes.podsCount", { n: u.pods.length }), " · ", `${n.status.os}/${n.status.arch}`, " · ", t("nodes.heartbeat", { age: age(n.status.lastHeartbeat) })),
    Object.keys(n.metadata.labels || {}).length ? h("div", { class: "labels" }, Object.entries(n.metadata.labels).map(([k, v]) => h("span", { class: "label" }, `${k}=${v}`))) : null);
}

export function renderList(root) {
  function draw() {
    mount(root,
      pageHeader(t("nav.nodes"), t("nodes.subtitle"), h("a", { class: "btn", href: "#/settings" }, "+ " + t("nodes.add"))),
      state.nodes.length ? h("div", { class: "cards" }, state.nodes.map(nodeCard)) : empty(t("nodes.none")),
      h("div", { class: "card hint-card" }, h("h3", null, t("nodes.aboutTitle")), h("p", null, t("nodes.aboutText"))));
  }
  draw();
  return { update: draw };
}

export function renderDetail(root, { name }) {
  function draw() {
    const n = node(name);
    if (!n) return mount(root, breadcrumb(h("a", { href: "#/nodes" }, t("nav.nodes")), name), empty(t("nodes.notFound")));
    const u = usage(n);
    mount(root,
      breadcrumb(h("a", { href: "#/nodes" }, t("nav.nodes")), name),
      pageHeader(name, null, nodeStatusPill(n)),
      h("div", { class: "grid-2" },
        h("div", { class: "card" }, h("h3", null, t("nodes.resources")),
          meter(t("nodes.cpuReserved"), u.cpu, parseCPU(n.status.capacity.cpu), fmtCPU),
          meter(t("nodes.memReserved"), u.mem, parseMem(n.status.capacity.memory), fmtMem),
          h("p", { class: "hint" }, t("nodes.reservedHint"))),
        h("div", { class: "card" }, infoGrid([
          [t("nodes.state"), [nodeStatusPill(n), n.status.message ? h("div", { class: "muted small" }, n.status.message) : null]],
          [t("nodes.lastHeartbeat"), `${age(n.status.lastHeartbeat)} (${dateTime(n.status.lastHeartbeat)})`],
          [t("nodes.ip"), n.status.hostIP],
          [t("nodes.system"), `${n.status.os}/${n.status.arch}`],
          [t("nodes.agentVersion"), n.status.agentVersion],
          [t("nodes.labels"), Object.keys(n.metadata.labels || {}).length ? Object.entries(n.metadata.labels).map(([k, v]) => pill(`${k}=${v}`, "muted")) : "—"],
          [t("nodes.joined"), dateTime(n.metadata.creationTimestamp)],
        ]))),
      h("div", { class: "card" }, h("h3", null, t("nodes.instances", { n: u.pods.length })),
        u.pods.length ? h("table", null,
          h("thead", null, h("tr", null, ["pods.name", "pods.app", "pods.status", "form.cpu", "form.memory"].map((k) => h("th", null, t(k))))),
          h("tbody", null, u.pods.map((p) => h("tr", null,
            h("td", { class: "mono" }, h("a", { href: `#/pods/${enc(p.metadata.name)}` }, p.metadata.name)),
            h("td", null, podAppLink(p)),
            h("td", null, podStatusPill(p)),
            h("td", null, p.spec.resources?.requests?.cpu || "—"),
            h("td", null, p.spec.resources?.requests?.memory || "—"))))) : h("p", { class: "muted" }, t("nodes.noInstances"))),
      h("h3", { class: "section-title" }, t("apps.tabEvents")),
      h("div", { class: "card" }, eventsTable(state.events.filter((e) => e.involvedObject.name === name), { showObject: false })));
  }
  draw();
  return { update: draw };
}
