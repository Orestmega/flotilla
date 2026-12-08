// Event log with filters.
import { h, mount, patch } from "../dom.js";
import { t } from "../i18n.js";
import { state } from "../state.js";
import { pageHeader, eventsTable } from "./common.js";

export function render(root) {
  let query = "", type = "", kind = "";
  const body = h("div");
  mount(root,
    pageHeader(t("nav.events"), t("events.subtitle")),
    h("div", { class: "toolbar" },
      h("input", { type: "search", class: "search", placeholder: t("common.search"), oninput: (e) => { query = e.target.value.toLowerCase(); draw(); } }),
      h("select", { onchange: (e) => { type = e.target.value; draw(); } },
        h("option", { value: "" }, t("events.allTypes")), h("option", { value: "Warning" }, t("events.onlyWarnings"))),
      h("select", { onchange: (e) => { kind = e.target.value; draw(); } },
        h("option", { value: "" }, t("events.allObjects")),
        ["Deployment", "DaemonSet", "Pod", "Job", "CronJob", "Service", "Node", "ReplicaSet"].map((k) => h("option", { value: k }, t("kind." + k, {}, k))))),
    body);
  function draw() {
    const evs = state.events.filter((e) =>
      (!type || e.type === type) && (!kind || e.involvedObject.kind === kind) &&
      (!query || `${e.reason} ${e.message} ${e.involvedObject.name}`.toLowerCase().includes(query)));
    patch(body, eventsTable(evs));
  }
  draw();
  return { update: draw };
}
