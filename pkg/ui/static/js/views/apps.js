// Apps (deployments): list and detail page.
import { post, del, get, enc } from "../api.js";
import { h, mount, age, dateTime, busy, button, toast, confirmDialog, infoGrid, empty, joinCommand, fmtKV, pill } from "../dom.js";
import { t } from "../i18n.js";
import { state, deployment, appPods, appReplicaSets, appServices, appStatus, revision, serviceURL } from "../state.js";
import { pageHeader, breadcrumb, appStatusPill, podStatusPill, readyDots, tabs, eventsTable, openLogs } from "./common.js";

// ------------------------------------------------------------ list

export function renderList(root) {
  let query = "";
  const search = h("input", { type: "search", class: "search", placeholder: t("common.search"), oninput: (e) => { query = e.target.value.toLowerCase(); draw(); } });
  const body = h("div");
  mount(root,
    pageHeader(t("nav.apps"), t("apps.subtitle"), h("a", { class: "btn primary", href: "#/apps/new" }, "+ " + t("apps.new"))),
    h("div", { class: "toolbar" }, search),
    body);
  function draw() {
    const deps = state.deployments.filter((d) => d.metadata.name.toLowerCase().includes(query));
    if (!state.deployments.length) {
      mount(body, empty(t("apps.empty"), h("a", { class: "btn primary", href: "#/apps/new" }, "+ " + t("apps.new")), h("a", { class: "btn", href: "#/" }, t("overview.launchDemo"))));
      return;
    }
    mount(body, h("table", null,
      h("thead", null, h("tr", null, ["apps.name", "apps.status", "apps.instances", "apps.version", "apps.address", "apps.updated"].map((k) => h("th", null, t(k))))),
      h("tbody", null, deps.map((d) => {
        const want = d.spec.replicas ?? 1;
        return h("tr", { class: "clickable", onclick: (e) => { if (!e.target.closest("a")) location.hash = `#/apps/${enc(d.metadata.name)}`; } },
          h("td", null, h("a", { href: `#/apps/${enc(d.metadata.name)}`, class: "strong" }, d.metadata.name)),
          h("td", null, appStatusPill(d)),
          h("td", null, `${d.status.readyReplicas}/${want} `, readyDots(d.status.readyReplicas, want)),
          h("td", null, d.status.revision ? t("apps.revisionN", { n: d.status.revision }) : "—"),
          h("td", null, addressLinks(d)),
          h("td", { class: "muted" }, age(lastChange(d))));
      }))));
  }
  draw();
  return { update: draw };
}

function addressLinks(d) {
  const links = appServices(d).flatMap((s) => s.spec.ports.map((p) => h("a", { href: serviceURL(p.port), target: "_blank", rel: "noopener", class: "ext" }, `${location.hostname}:${p.port}`)));
  return links.length ? links : h("span", { class: "muted" }, "—");
}

function lastChange(d) {
  const rs = appReplicaSets(d)[0];
  return rs ? rs.metadata.creationTimestamp : d.metadata.creationTimestamp;
}

// ------------------------------------------------------------ detail

export function renderDetail(root, { name }) {
  let activeTab = "overview";
  let manifestCache = { rv: 0, text: "" };

  function draw() {
    const d = deployment(name);
    if (!d) {
      mount(root, breadcrumb(h("a", { href: "#/apps" }, t("nav.apps")), name), empty(state.loaded ? t("apps.notFound") : t("common.loading")));
      return;
    }
    const want = d.spec.replicas ?? 1;
    const svcs = appServices(d);
    const tb = tabs([
      ["overview", t("apps.tabOverview"), () => overviewTab(d)],
      ["history", t("apps.tabHistory"), () => historyTab(d)],
      ["events", t("apps.tabEvents"), () => eventsTab(d)],
      ["yaml", "YAML", () => yamlTab(d)],
    ], activeTab);
    tb.el.addEventListener("click", () => { activeTab = tb.active(); });

    mount(root,
      breadcrumb(h("a", { href: "#/apps" }, t("nav.apps")), name),
      pageHeader(name, null,
        svcs.length ? h("a", { class: "btn", href: serviceURL(svcs[0].spec.ports[0].port), target: "_blank", rel: "noopener" }, "↗ " + t("apps.open")) : null,
        h("a", { class: "btn", href: `#/apps/${enc(name)}/edit` }, "✎ " + t("common.edit")),
        button("↻ " + t("apps.restart"), (e) => restart(e.currentTarget, name)),
        button("🗑 " + t("common.delete"), () => remove(d, svcs), "danger")),
      h("div", { class: "summary" },
        h("div", null, h("div", { class: "muted small" }, t("apps.status")), appStatusPill(d)),
        h("div", null, h("div", { class: "muted small" }, t("apps.instances")),
          h("div", { class: "scale" },
            button("−", (e) => scale(e.currentTarget, name, Math.max(0, want - 1)), "small"),
            h("b", null, `${d.status.readyReplicas} / ${want}`),
            button("+", (e) => scale(e.currentTarget, name, want + 1), "small"))),
        h("div", null, h("div", { class: "muted small" }, t("apps.version")), h("b", null, d.status.revision ? t("apps.revisionN", { n: d.status.revision }) : "—")),
        h("div", null, h("div", { class: "muted small" }, t("apps.address")), addressLinks(d))),
      rolloutBanner(d),
      tb.el);
  }

  function overviewTab(d) {
    const spec = d.spec.template.spec;
    const pods = appPods(d.metadata.name);
    const probe = spec.readinessProbe || spec.livenessProbe;
    const health = !probe ? t("form.healthNone")
      : probe.httpGet ? `HTTP GET ${probe.httpGet.path || "/"}` : probe.tcpSocket ? t("form.healthTcp") : `exec ${joinCommand(probe.exec.command)}`;
    return h("div", null,
      h("div", { class: "card" },
        h("h3", null, t("apps.instancesTitle")),
        pods.length === 0 ? h("p", { class: "muted" }, t("apps.noInstances")) : h("table", null,
          h("thead", null, h("tr", null, ["pods.name", "pods.status", "pods.restarts", "pods.node", "pods.address", "pods.age", ""].map((k) => h("th", null, k ? t(k) : "")))),
          h("tbody", null, pods.map((p) => h("tr", null,
            h("td", { class: "mono" }, h("a", { href: `#/pods/${enc(p.metadata.name)}` }, p.metadata.name)),
            h("td", null, podStatusPill(p)),
            h("td", null, p.status.restartCount || 0),
            h("td", null, p.spec.nodeName ? h("a", { href: `#/nodes/${enc(p.spec.nodeName)}` }, p.spec.nodeName) : h("span", { class: "muted" }, t("pods.waiting"))),
            h("td", { class: "mono small" }, Object.values(p.status.ports || {}).map((port) => `${p.status.hostIP}:${port}`).join(", ") || "—"),
            h("td", { class: "muted" }, age(p.metadata.creationTimestamp)),
            h("td", { class: "right" }, button(t("pods.logs"), () => openLogs(p.metadata.name), "small"))))))),
      h("div", { class: "grid-2" },
        h("div", { class: "card" }, h("h3", null, t("apps.settings")), infoGrid([
          [t("form.command"), h("code", null, joinCommand([...(spec.command || []), ...(spec.args || [])]))],
          spec.workingDir ? [t("form.workingDir"), h("code", null, spec.workingDir)] : null,
          [t("form.ports"), (spec.ports || []).map((p) => p.name).join(", ")],
          [t("form.health"), health],
          [t("form.restartPolicy"), t("form.restart." + spec.restartPolicy)],
          [t("form.resources"), `CPU ${spec.resources?.requests?.cpu || "—"} · RAM ${spec.resources?.requests?.memory || "—"}`],
          [t("form.strategy"), t("form.strategy." + d.spec.strategy.type)],
          spec.nodeSelector ? [t("form.nodeSelector"), fmtKV(spec.nodeSelector)] : null,
          [t("apps.created"), dateTime(d.metadata.creationTimestamp)],
        ])),
        h("div", { class: "card" }, h("h3", null, t("form.env")),
          (spec.env || []).length ? h("table", { class: "compact" }, h("tbody", null, spec.env.map((e) => h("tr", null, h("td", { class: "mono" }, e.name), h("td", { class: "mono wrap" }, e.value)))))
            : h("p", { class: "muted" }, t("form.noEnv")))));
  }

  function historyTab(d) {
    const rss = appReplicaSets(d);
    const current = d.status.revision;
    return h("div", { class: "card" },
      h("p", { class: "muted" }, t("apps.historyHint")),
      h("table", null,
        h("thead", null, h("tr", null, ["apps.version", "apps.when", "apps.changeNote", "form.command", "form.env", ""].map((k) => h("th", null, k ? t(k) : "")))),
        h("tbody", null, rss.map((rs) => {
          const spec = rs.spec.template.spec;
          const rev = revision(rs);
          return h("tr", null,
            h("td", null, h("b", null, t("apps.revisionN", { n: rev })), rev === current ? [" ", pill(t("apps.current"), "ok")] : null),
            h("td", { class: "muted nowrap", title: dateTime(rs.metadata.creationTimestamp) }, age(rs.metadata.creationTimestamp)),
            h("td", null, rs.metadata.annotations?.["flotilla.io/change-cause"] || h("span", { class: "muted" }, "—")),
            h("td", { class: "mono small wrap" }, joinCommand([...(spec.command || []), ...(spec.args || [])])),
            h("td", { class: "mono small wrap" }, (spec.env || []).map((e) => `${e.name}=${e.value}`).join(" ")),
            h("td", { class: "right" }, rev === current ? null : button("↶ " + t("apps.rollback"), (e) => rollback(e.currentTarget, d.metadata.name, rev), "small")));
        }))));
  }

  function eventsTab(d) {
    const names = new Set([d.metadata.name, ...appPods(d.metadata.name).map((p) => p.metadata.name), ...appReplicaSets(d).map((r) => r.metadata.name)]);
    const evs = state.events.filter((e) => names.has(e.involvedObject.name) || e.involvedObject.name.startsWith(d.metadata.name + "-"));
    return h("div", { class: "card" }, eventsTable(evs));
  }

  function yamlTab(d) {
    const pre = h("pre", { class: "code" }, manifestCache.text || t("common.loading"));
    const box = h("div", { class: "card" },
      h("div", { class: "row" }, h("p", { class: "muted spacer" }, t("apps.yamlHint")),
        button(t("common.copy"), () => navigator.clipboard?.writeText(pre.textContent).then(() => toast(t("common.copied"))), "small"),
        h("a", { class: "btn small", href: `#/apps/${enc(d.metadata.name)}/edit?yaml` }, t("apps.editYaml"))),
      pre);
    if (manifestCache.rv !== d.metadata.resourceVersion) {
      const svcs = appServices(d);
      Promise.all([get(`/api/v1/deployments/${enc(d.metadata.name)}?format=manifest`), ...svcs.map((s) => get(`/api/v1/services/${enc(s.metadata.name)}?format=manifest`))])
        .then((parts) => {
          manifestCache = { rv: d.metadata.resourceVersion, text: parts.join("---\n") };
          pre.textContent = manifestCache.text;
        })
        .catch((e) => { pre.textContent = e.message; });
    }
    return box;
  }

  draw();
  return { update: draw };
}

function rolloutBanner(d) {
  const want = d.spec.replicas ?? 1;
  const s = d.status;
  const status = appStatus(d);
  if (status !== "updating" && status !== "degraded") return null;
  const pct = want ? Math.round((Math.min(s.updatedReplicas, want) + Math.min(s.readyReplicas, want)) / (2 * want) * 100) : 100;
  const text = status === "updating"
    ? t("apps.updating", { rev: s.revision, updated: s.updatedReplicas, ready: s.readyReplicas, want })
    : t("apps.degraded", { ready: s.readyReplicas, want });
  return h("div", { class: `banner ${status === "updating" ? "info" : "warn"}` },
    h("div", null, text),
    h("div", { class: "bar big" }, h("div", { style: { width: pct + "%" } })));
}

async function scale(btn, name, replicas) {
  await busy(btn, () => post(`/api/v1/deployments/${enc(name)}/scale`, { replicas }));
}

async function restart(btn, name) {
  const ok = await confirmDialog({ title: t("apps.restart"), message: t("apps.restartConfirm", { name }), confirmLabel: t("apps.restart") });
  if (!ok) return;
  await busy(btn, async () => {
    await post(`/api/v1/deployments/${enc(name)}/restart`);
    toast(t("apps.restarting"));
  });
}

async function rollback(btn, name, rev) {
  const ok = await confirmDialog({ title: t("apps.rollback"), message: t("apps.rollbackConfirm", { name, rev }), confirmLabel: t("apps.rollback") });
  if (!ok) return;
  await busy(btn, async () => {
    await post(`/api/v1/deployments/${enc(name)}/rollback`, { toRevision: rev });
    toast(t("apps.rollingBack", { rev }));
  });
}

async function remove(d, svcs) {
  const name = d.metadata.name;
  const alsoSvc = svcs.length ? h("input", { type: "checkbox", checked: true }) : null;
  const ok = await confirmDialog({
    title: t("apps.deleteTitle"),
    message: t("apps.deleteConfirm", { name }),
    confirmLabel: t("common.delete"),
    danger: true,
    extra: alsoSvc ? h("label", { class: "check" }, alsoSvc, t("apps.deleteServices", { names: svcs.map((s) => s.metadata.name).join(", ") })) : null,
  });
  if (!ok) return;
  try {
    await del(`/api/v1/deployments/${enc(name)}`);
    if (alsoSvc?.checked) {
      for (const s of svcs) await del(`/api/v1/services/${enc(s.metadata.name)}`).catch(() => {});
    }
    toast(t("apps.deleted", { name }));
    location.hash = "#/apps";
  } catch (e) {
    toast(e.message, "bad");
  }
}

