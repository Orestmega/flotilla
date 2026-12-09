// Event log: what happened in the cluster, and who changed what.
import { h, mount, patch, allow } from "../dom.js";
import { t } from "../i18n.js";
import { state } from "../state.js";
import { pageHeader, eventsTable, auditTable, tabs } from "./common.js";

export function render(root) {
  let query = "", type = "", kind = "";
  let active = location.hash.includes("?audit") ? "audit" : "system";
  const body = h("div");
  const filters = h("div", { class: "toolbar" },
    h("input", { type: "search", class: "search", placeholder: t("common.search"), oninput: (e) => { query = e.target.value.toLowerCase(); draw(); } }),
    h("select", { class: "system-only", onchange: (e) => { type = e.target.value; draw(); } },
      h("option", { value: "" }, t("events.allTypes")), h("option", { value: "Warning" }, t("events.onlyWarnings"))),
    h("select", { class: "system-only", onchange: (e) => { kind = e.target.value; draw(); } },
      h("option", { value: "" }, t("events.allObjects")),
      ["Deployment", "DaemonSet", "Pod", "Job", "CronJob", "Service", "Node", "ReplicaSet"].map((k) => h("option", { value: k }, t("kind." + k, {}, k)))));
  mount(root, pageHeader(t("nav.events"), t("events.subtitle")), filters, body);

  function systemTab() {
    const evs = state.events.filter((e) =>
      (!type || e.type === type) && (!kind || e.involvedObject.kind === kind) &&
      (!query || `${e.reason} ${e.message} ${e.involvedObject.name}`.toLowerCase().includes(query)));
    return eventsTable(evs);
  }
  function auditTab() {
    const list = state.audit.filter((e) => !query || `${e.user} ${e.action} ${e.resource} ${e.name} ${e.project} ${e.detail}`.toLowerCase().includes(query));
    return h("div", null, h("p", { class: "hint", style: { margin: "0 0 12px" } }, t("audit.hint")), auditTable(list));
  }
  function draw() {
    const items = [["system", t("events.tabSystem"), systemTab, "activity"]];
    if (allow("list", "audit", "")) items.push(["audit", t("events.tabAudit"), auditTab, "users"]);
    filters.querySelectorAll(".system-only").forEach((el) => { el.hidden = active === "audit"; });
    patch(body, tabs(items, active, (k) => { active = k; draw(); }));
  }
  draw();
  return { update: draw };
}
