// Event log: what happened in the cluster, and who changed what.
import { h, mount, patch, allow, emptyState } from "../dom.js";
import { t } from "../i18n.js";
import { eventSearchText, fold } from "../i18n-events.js";
import { state, watchAudit } from "../state.js";
import { pageHeader, eventsTable, auditTable, auditSearchText, tabs, urlTab, noMatches, tableSkeleton } from "./common.js";

const KINDS = ["Deployment", "DaemonSet", "Pod", "Job", "CronJob", "Service", "Node", "ReplicaSet"];

export function render(root) {
  let active = urlTab();
  let stopAudit = null; // the audit log is only read while its tab is open
  const body = h("div");
  mount(root, pageHeader(t("nav.events"), t("events.subtitle")), body);

  // The filters stay as they are while the list below them changes.
  const search = () => h("input", { type: "search", class: "search", placeholder: t("common.search"), "aria-label": t("common.search"), oninput: () => draw() });
  const choice = (label, all, options) => h("select", { "aria-label": label, onchange: () => draw() }, h("option", { value: "" }, all), options.map(([v, l]) => h("option", { value: v }, l)));
  const tools = (...controls) => {
    const el = h("div", { class: "toolbar" }, controls);
    el._keep = true;
    return { el, clear: () => { for (const c of controls) c.value = ""; draw(); } };
  };
  const found = (input, list, text) => {
    const query = fold(input.value.trim());
    return query ? list.filter((e) => text(e).includes(query)) : list;
  };
  const eventSearch = search(), auditSearch = search();
  const type = choice(t("events.type"), t("events.allTypes"), [["Warning", t("events.onlyWarnings")]]);
  const kind = choice(t("events.object"), t("events.allObjects"), KINDS.map((k) => [k, k === "DaemonSet" ? t("events.kindDaemon") : t("kind." + k, {}, k)]));
  const eventTools = tools(eventSearch, type, kind), auditTools = tools(auditSearch);

  function systemTab() {
    const list = found(eventSearch, state.events, eventSearchText)
      .filter((e) => (!type.value || e.type === type.value) && (!kind.value || e.involvedObject.kind === kind.value));
    if (!state.events.length) return emptyState("activity", t("ui.noEvents"), t("ui.noEventsHint"));
    return [eventTools.el, list.length ? eventsTable(list) : noMatches(eventTools.clear)];
  }
  function auditTab() {
    const list = found(auditSearch, state.audit, auditSearchText);
    const hint = h("p", { class: "hint", style: { margin: "0 0 12px" } }, t("audit.hint"));
    if (!state.auditLoaded) return [hint, auditTools.el, tableSkeleton(6)];
    if (!state.audit.length) return emptyState("users", t("ui.noActions"), t("audit.hint"));
    return [hint, auditTools.el, list.length ? auditTable(list) : noMatches(auditTools.clear)];
  }
  function draw() {
    const items = [["system", t("events.tabSystem"), systemTab, "activity"]];
    if (allow("list", "audit", "")) items.push(["audit", t("events.tabAudit"), auditTab, "users"]);
    if (!items.some((i) => i[0] === active)) active = "system";
    if (active === "audit") stopAudit ??= watchAudit();
    else if (stopAudit) {
      stopAudit();
      stopAudit = null;
    }
    patch(body, tabs(items, active, (k) => { active = k; draw(); }));
  }
  draw();
  return { update: draw, destroy: () => stopAudit?.() };
}
