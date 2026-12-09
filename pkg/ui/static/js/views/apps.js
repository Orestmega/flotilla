// Apps (deployments and daemon sets): list and detail pages.
import { post, del, get, put, enc } from "../api.js";
import { h, mount, patch, age, dateTime, busy, button, toast, confirmDialog, infoGrid, joinCommand, fmtKV, pill, emptyState, avatar, iconButton, parseCPU, parseMem, allow } from "../dom.js";
import { icon } from "../icons.js";
import { t } from "../i18n.js";
import {
  state, deployment, daemonset, appPods, appReplicaSets, appServices, appStatus, revision, serviceURL, usageOf, autoscaler, podUsage, projOf,
} from "../state.js";
import { pageHeader, breadcrumb, appStatusPill, podStatusPill, readyDots, tabs, eventsTable, activityList, openLogs, metricsCard, usageText, totalsBar } from "./common.js";

// ------------------------------------------------------------ list

export function renderList(root) {
  let query = "";
  const search = h("input", { type: "search", class: "search", placeholder: t("common.search"), oninput: (e) => { query = e.target.value.toLowerCase(); draw(); } });
  const body = h("div");
  mount(root,
    pageHeader(t("nav.apps"), t("apps.subtitle"),
      h("a", { class: "btn", href: "#/apps/new", can: ["create", "deployments"] }, icon("sparkles", 15), t("overview.templates")),
      h("a", { class: "btn primary", href: "#/apps/new/blank", can: ["create", "deployments"] }, icon("plus", 15), t("apps.new"))),
    h("div", { class: "toolbar" }, search),
    body);
  function draw() {
    const rows = [
      ...state.deployments.map((d) => ({ d, kind: "Deployment", href: `#/apps/${enc(d.metadata.name)}`, want: d.spec.replicas ?? 1, ready: d.status.readyReplicas })),
      ...state.daemonsets.map((d) => ({ d, kind: "DaemonSet", href: `#/daemonsets/${enc(d.metadata.name)}`, want: d.status.desired, ready: d.status.ready })),
    ].filter((r) => r.d.metadata.name.toLowerCase().includes(query));
    if (!state.deployments.length && !state.daemonsets.length) {
      patch(body, emptyState("apps", t("apps.empty"), t("apps.emptyHint"),
        h("a", { class: "btn primary", href: "#/apps/new", can: ["create", "deployments"] }, icon("sparkles", 15), t("overview.templates")),
        h("a", { class: "btn", href: "#/" }, icon("play", 15), t("overview.launchDemo"))));
      return;
    }
    const allPods = rows.flatMap((r) => appPods(r.d.metadata.name, r.kind));
    patch(body, totalsBar(t("totals.apps", { n: rows.length, pods: allPods.length }), usageOf(allPods, parseCPU, parseMem)), h("div", { class: "table-wrap" }, h("table", null,
      h("thead", null, h("tr", null, ["apps.name", "apps.status", "apps.instances", "metrics.usage", "apps.version", "apps.address", "apps.updated"].map((k) => h("th", null, t(k))))),
      h("tbody", null, rows.map(({ d, kind, href, want, ready }) => {
        const pods = appPods(d.metadata.name, kind);
        const hpa = kind === "Deployment" ? autoscaler(d.metadata.name) : null;
        return h("tr", { class: "clickable", onclick: (e) => { if (!e.target.closest("a")) location.hash = href; } },
          h("td", null, h("div", { class: "name-cell" }, avatar(d.metadata.name), h("div", null,
            h("a", { href, class: "strong" }, d.metadata.name),
            h("div", { class: "row small" },
              kind === "DaemonSet" ? h("span", { class: "tag" }, icon("server", 11), t("apps.everyNode")) : null,
              hpa ? h("span", { class: "tag accent" }, icon("zap", 11), t("apps.autoscaled")) : null,
              d.spec.template.spec.source?.git ? h("span", { class: "tag" }, icon("git", 11), "Git") : null)))),
          h("td", null, appStatusPill(d, kind)),
          h("td", { class: "nowrap" }, `${ready}/${want} `, readyDots(ready, want)),
          h("td", null, usageText(usageOf(pods, parseCPU, parseMem))),
          h("td", { class: "mono" }, kind === "Deployment" && d.status.revision ? `v${d.status.revision}` : "—"),
          h("td", null, kind === "Deployment" ? addressLinks(d) : h("span", { class: "faint" }, "—")),
          h("td", { class: "faint nowrap" }, age(kind === "Deployment" ? lastChange(d) : d.metadata.creationTimestamp)));
      })))));
  }
  draw();
  return { update: draw };
}

function addressLinks(d) {
  const links = appServices(d).flatMap((s) => s.spec.ports.map((p) => h("a", { href: serviceURL(p.port), target: "_blank", rel: "noopener", class: "ext" }, `${location.hostname}:${p.port}`, icon("external", 12))));
  return links.length ? links : h("span", { class: "faint" }, "—");
}

function lastChange(d) {
  const rs = appReplicaSets(d)[0];
  return rs ? rs.metadata.creationTimestamp : d.metadata.creationTimestamp;
}

function instancesTable(pods) {
  if (!pods.length) return h("p", { class: "muted" }, t("apps.noInstances"));
  return h("table", null,
    h("thead", null, h("tr", null, ["pods.name", "pods.status", "metrics.usage", "pods.restarts", "pods.node", "pods.address", "pods.age", ""].map((k) => h("th", null, k ? t(k) : "")))),
    h("tbody", null, pods.map((p) => h("tr", null,
      h("td", { class: "mono" }, h("a", { href: `#/pods/${enc(p.metadata.name)}` }, p.metadata.name)),
      h("td", null, podStatusPill(p)),
      h("td", null, usageText(podUsage(p.metadata.name))),
      h("td", null, p.status.restartCount || 0),
      h("td", null, p.spec.nodeName ? h("a", { href: `#/nodes/${enc(p.spec.nodeName)}` }, p.spec.nodeName) : h("span", { class: "faint" }, t("pods.waiting"))),
      h("td", { class: "mono small" }, Object.values(p.status.ports || {}).map((port) => `${p.status.hostIP}:${port}`).join(", ") || "—"),
      h("td", { class: "faint" }, age(p.metadata.creationTimestamp)),
      h("td", { class: "right" }, iconButton("terminal", t("pods.logs"), () => openLogs(p.metadata.name), "small"))))));
}

function settingsCard(spec, extra = []) {
  const probe = spec.readinessProbe || spec.livenessProbe;
  const health = !probe ? t("form.healthNone")
    : probe.httpGet ? `HTTP GET ${probe.httpGet.path || "/"}` : probe.tcpSocket ? t("form.healthTcp") : `exec ${joinCommand(probe.exec.command)}`;
  const g = spec.source?.git;
  const vols = (spec.volumes || []).map((v) => `${v.name} (${v.persistent ? t("form.vol.persistent") : v.emptyDir ? t("form.vol.temp") : v.hostPath ? v.hostPath : v.configMap ? "config " + v.configMap : "secret " + v.secret})`);
  const from = (spec.envFrom || []).map((e) => (e.configMapRef ? "⚙ " + e.configMapRef.name : "🔑 " + e.secretRef.name));
  return h("div", { class: "card" }, h("h3", null, icon("settings", 15), t("apps.settings")), infoGrid([
    [t("form.command"), h("code", null, joinCommand([...(spec.command || []), ...(spec.args || [])]))],
    g ? [t("form.source"), h("span", null, icon("git", 13), " ", g.url, g.branch ? ` (${g.branch})` : "")] : null,
    spec.workingDir ? [t("form.workingDir"), h("code", null, spec.workingDir)] : null,
    [t("form.ports"), (spec.ports || []).map((p) => p.name).join(", ") || "—"],
    [t("form.health"), health],
    [t("form.restartPolicy"), t("form.restart." + spec.restartPolicy)],
    [t("form.resources"), `CPU ${spec.resources?.requests?.cpu || "—"} · RAM ${spec.resources?.requests?.memory || "—"}${spec.resources?.limits?.memory ? " · " + t("form.limit") + " " + spec.resources.limits.memory : ""}`],
    vols.length ? [t("form.volumes"), vols.join(", ")] : null,
    from.length ? [t("form.envFrom"), from.join(", ")] : null,
    spec.nodeSelector ? [t("form.nodeSelector"), fmtKV(spec.nodeSelector)] : null,
    ...extra,
  ]));
}

function envCard(spec) {
  return h("div", { class: "card" }, h("h3", null, icon("key", 15), t("form.env")),
    (spec.env || []).length ? h("table", { class: "compact" }, h("tbody", null, spec.env.map((e) => h("tr", null,
      h("td", { class: "mono" }, e.name),
      h("td", { class: "mono wrap" }, e.valueFrom ? h("span", { class: "tag" }, icon("key", 11), (e.valueFrom.secretKeyRef || e.valueFrom.configMapKeyRef).name + "/" + (e.valueFrom.secretKeyRef || e.valueFrom.configMapKeyRef).key) : e.value)))))
      : h("p", { class: "muted" }, t("form.noEnv")));
}

// ------------------------------------------------------------ deployment detail

export function renderDetail(root, { name }) {
  let activeTab = "overview";
  let manifestCache = { rv: 0, text: "" };
  const metrics = metricsCard(t("metrics.appUsage"), `/api/v1/metrics/deployments/${enc(name)}`);

  function draw() {
    const d = deployment(name);
    if (!d) {
      patch(root, breadcrumb(h("a", { href: "#/apps" }, t("nav.apps")), name), emptyState("apps", state.loaded ? t("apps.notFound") : t("common.loading")));
      return;
    }
    const want = d.spec.replicas ?? 1;
    const svcs = appServices(d);
    const hpa = autoscaler(name);
    const tb = tabs([
      ["overview", t("apps.tabOverview"), () => overviewTab(d), "home"],
      ["history", t("apps.tabHistory"), () => historyTab(d), "undo"],
      ["events", t("apps.tabEvents"), () => eventsTab(d), "activity"],
      ["yaml", "YAML", () => yamlTab(d), "file"],
    ], activeTab, (k) => { activeTab = k; draw(); });

    patch(root,
      breadcrumb(h("a", { href: "#/apps" }, t("nav.apps")), name),
      pageHeader([avatar(name), h("h1", null, name), appStatusPill(d)], null,
        svcs.length ? h("a", { class: "btn", href: serviceURL(svcs[0].spec.ports[0].port), target: "_blank", rel: "noopener" }, icon("external", 15), t("apps.open")) : null,
        h("a", { class: "btn", href: `#/apps/${enc(name)}/edit`, can: ["update", "deployments", projOf(d)] }, icon("edit", 15), t("common.edit")),
        allow("update", "deployments", projOf(d)) && iconButton("refresh", t("apps.restart"), (e) => restart(e.currentTarget, name)),
        allow("delete", "deployments", projOf(d)) && iconButton("trash", "", () => remove(d, svcs, hpa), "danger icon-only")),
      h("div", { class: "summary" },
        h("div", null, h("span", { class: "label" }, t("apps.instances")),
          h("div", { class: "scale" },
            hpa || !allow("update", "deployments", projOf(d)) ? null : button("−", (e) => scale(e.currentTarget, name, Math.max(0, want - 1)), "small icon-only"),
            h("b", null, `${d.status.readyReplicas} / ${want}`),
            hpa ? h("span", { class: "tag accent" }, icon("zap", 11), t("apps.autoscaled")) : !allow("update", "deployments", projOf(d)) ? null : button("+", (e) => scale(e.currentTarget, name, want + 1), "small icon-only"))),
        h("div", null, h("span", { class: "label" }, t("apps.version")), h("b", { class: "mono" }, d.status.revision ? `v${d.status.revision}` : "—")),
        h("div", null, h("span", { class: "label" }, t("metrics.usage")), usageText(usageOf(appPods(name), parseCPU, parseMem))),
        h("div", null, h("span", { class: "label" }, t("apps.address")), addressLinks(d))),
      rolloutBanner(d),
      tb);
  }

  function overviewTab(d) {
    const spec = d.spec.template.spec;
    const hpa = autoscaler(d.metadata.name);
    const g = spec.source?.git;
    return h("div", null,
      metrics.el,
      h("div", { class: "card" }, h("h3", null, icon("layers", 15), t("apps.instancesTitle")), instancesTable(appPods(d.metadata.name))),
      (hpa || g) ? h("div", { class: "grid-2" }, hpa ? autoscalerCard(hpa) : null, g ? gitCard(d, g) : null) : null,
      h("div", { class: "grid-2" }, settingsCard(spec, [
        [t("form.strategy"), t("form.strategy." + d.spec.strategy.type)],
        [t("apps.created"), dateTime(d.metadata.creationTimestamp)],
      ]), envCard(spec)));
  }

  function historyTab(d) {
    const rss = appReplicaSets(d);
    const current = d.status.revision;
    return h("div", { class: "card flush" },
      h("p", { class: "muted", style: { padding: "16px 20px 0", margin: 0 } }, t("apps.historyHint")),
      h("table", null,
        h("thead", null, h("tr", null, ["apps.version", "apps.when", "apps.changeNote", "form.command", "form.env", ""].map((k) => h("th", null, k ? t(k) : "")))),
        h("tbody", null, rss.map((rs) => {
          const spec = rs.spec.template.spec;
          const rev = revision(rs);
          return h("tr", null,
            h("td", { class: "nowrap" }, h("b", { class: "mono" }, `v${rev}`), rev === current ? [" ", pill(t("apps.current"), "ok")] : null),
            h("td", { class: "faint nowrap", title: dateTime(rs.metadata.creationTimestamp) }, age(rs.metadata.creationTimestamp)),
            h("td", null, rs.metadata.annotations?.["flotilla.io/change-cause"] || h("span", { class: "faint" }, "—")),
            h("td", { class: "mono small wrap" }, joinCommand([...(spec.command || []), ...(spec.args || [])]), spec.source?.git?.commit ? h("div", { class: "faint" }, icon("git", 11), " ", spec.source.git.commit.slice(0, 7)) : null),
            h("td", { class: "mono small wrap" }, (spec.env || []).filter((e) => !e.valueFrom).map((e) => `${e.name}=${e.value}`).join(" ")),
            h("td", { class: "right" }, rev === current ? null : iconButton("undo", t("apps.rollback"), (e) => rollback(e.currentTarget, d.metadata.name, rev), "small")));
        }))));
  }

  function eventsTab(d) {
    const names = new Set([d.metadata.name, ...appPods(d.metadata.name).map((p) => p.metadata.name), ...appReplicaSets(d).map((r) => r.metadata.name)]);
    const evs = state.events.filter((e) => names.has(e.involvedObject.name) || e.involvedObject.name.startsWith(d.metadata.name + "-"));
    const actions = state.audit.filter((e) => e.resource === "deployments" && e.name === d.metadata.name);
    return activityList(evs, actions);
  }

  function yamlTab(d) {
    const pre = h("pre", { class: "code" }, manifestCache.text || t("common.loading"));
    const box = h("div", { class: "card" },
      h("div", { class: "row" }, h("p", { class: "muted spacer", style: { margin: 0 } }, t("apps.yamlHint")),
        iconButton("copy", t("common.copy"), () => navigator.clipboard?.writeText(pre.textContent).then(() => toast(t("common.copied"))), "small"),
        h("a", { class: "btn small", href: `#/apps/${enc(d.metadata.name)}/edit?yaml` }, icon("edit", 13), t("apps.editYaml"))),
      pre);
    if (manifestCache.rv !== d.metadata.resourceVersion) {
      const extra = [...appServices(d).map((s) => `/api/v1/services/${enc(s.metadata.name)}?format=manifest`)];
      const hpa = autoscaler(d.metadata.name);
      if (hpa) extra.push(`/api/v1/autoscalers/${enc(hpa.metadata.name)}?format=manifest`);
      Promise.all([get(`/api/v1/deployments/${enc(d.metadata.name)}?format=manifest`), ...extra.map((u) => get(u))])
        .then((parts) => {
          manifestCache = { rv: d.metadata.resourceVersion, text: parts.join("---\n") };
          pre.textContent = manifestCache.text;
        })
        .catch((e) => { pre.textContent = e.message; });
    }
    return box;
  }

  draw();
  return { update: draw, destroy: metrics.stop };
}

function autoscalerCard(a) {
  const s = a.status;
  const target = a.spec.targetCPUPercent ? `CPU ${a.spec.targetCPUPercent}%` : `RAM ${a.spec.targetMemoryPercent}%`;
  const current = s.currentCPUPercent != null ? `CPU ${s.currentCPUPercent}%` : s.currentMemoryPercent != null ? `RAM ${s.currentMemoryPercent}%` : "—";
  return h("div", { class: "card" },
    h("div", { class: "card-head" }, h("h3", null, icon("zap", 15), t("hpa.title")), pill(t("hpa.active"), "ok")),
    infoGrid([
      [t("hpa.range"), `${a.spec.minReplicas} – ${a.spec.maxReplicas}`],
      [t("hpa.target"), target],
      [t("hpa.current"), h("b", null, current)],
      [t("hpa.lastScale"), s.lastScaleTime ? age(s.lastScaleTime) : "—"],
      s.message ? [t("hpa.note"), h("span", { class: "warn-text" }, s.message)] : null,
    ]),
    h("p", { class: "hint", style: { marginTop: "12px" } }, t("hpa.hint")));
}

function gitCard(d, g) {
  return h("div", { class: "card" },
    h("div", { class: "card-head" }, h("h3", null, icon("git", 15), t("git.title")),
      allow("update", "deployments", projOf(d)) && iconButton("refresh", t("git.pull"), (e) => busy(e.currentTarget, async () => {
        const res = await post(`/api/v1/deployments/${enc(d.metadata.name)}/pull`);
        toast(res.commit === g.commit ? t("git.upToDate") : t("git.deploying", { commit: res.commit.slice(0, 7) }));
      }), "small")),
    infoGrid([
      [t("git.repo"), h("a", { href: g.url.startsWith("http") ? g.url : null, target: "_blank", rel: "noopener" }, g.url)],
      [t("git.branch"), g.branch || "—"],
      [t("git.commit"), g.commit ? h("code", null, g.commit.slice(0, 7)) : h("span", { class: "faint" }, t("git.resolving"))],
      [t("git.auto"), g.pollIntervalSeconds ? t("git.every", { n: g.pollIntervalSeconds }) : t("git.manual")],
      g.build ? [t("git.build"), h("code", null, g.build)] : null,
    ]));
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
    h("div", { class: "row" }, status === "updating" ? h("span", { class: "spinner" }) : icon("alert", 15), text),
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

async function remove(d, svcs, hpa) {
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
    if (hpa) await del(`/api/v1/autoscalers/${enc(hpa.metadata.name)}`).catch(() => {});
    if (alsoSvc?.checked) {
      for (const s of svcs) await del(`/api/v1/services/${enc(s.metadata.name)}`).catch(() => {});
    }
    toast(t("apps.deleted", { name }));
    location.hash = "#/apps";
  } catch (e) {
    toast(e.message, "bad");
  }
}

// ------------------------------------------------------------ daemon set detail

export function renderDaemonSet(root, { name }) {
  let activeTab = "overview";
  function draw() {
    const d = daemonset(name);
    if (!d) {
      patch(root, breadcrumb(h("a", { href: "#/apps" }, t("nav.apps")), name), emptyState("apps", state.loaded ? t("apps.notFound") : t("common.loading")));
      return;
    }
    const s = d.status;
    const pods = appPods(name, "DaemonSet");
    const tb = tabs([
      ["overview", t("apps.tabOverview"), () => h("div", null,
        h("div", { class: "card" }, h("h3", null, icon("layers", 15), t("ds.perNode")), instancesTable(pods)),
        h("div", { class: "grid-2" }, settingsCard(d.spec.template.spec), envCard(d.spec.template.spec))), "home"],
      ["events", t("apps.tabEvents"), () => eventsTable(state.events.filter((e) => e.involvedObject.name === name || e.involvedObject.name.startsWith(name + "-"))), "activity"],
    ], activeTab, (k) => { activeTab = k; draw(); });
    patch(root,
      breadcrumb(h("a", { href: "#/apps" }, t("nav.apps")), name),
      pageHeader([avatar(name), h("h1", null, name), appStatusPill(d, "DaemonSet"), h("span", { class: "tag" }, icon("server", 11), t("apps.everyNode"))], t("ds.subtitle"),
        h("a", { class: "btn", href: `#/daemonsets/${enc(name)}/edit`, can: ["update", "daemonsets", projOf(d)] }, icon("edit", 15), t("common.edit")),
        allow("update", "daemonsets", projOf(d)) && iconButton("refresh", t("apps.restart"), (e) => busy(e.currentTarget, async () => {
          const cur = await get(`/api/v1/daemonsets/${enc(name)}`);
          cur.spec.template.metadata.annotations = { ...(cur.spec.template.metadata.annotations || {}), "flotilla.io/restartedAt": new Date().toISOString() };
          delete cur.metadata.resourceVersion;
          await put(`/api/v1/daemonsets/${enc(name)}`, cur);
          toast(t("apps.restarting"));
        })),
        allow("delete", "daemonsets", projOf(d)) && iconButton("trash", "", async () => {
          const ok = await confirmDialog({ title: t("apps.deleteTitle"), message: t("apps.deleteConfirm", { name }), confirmLabel: t("common.delete"), danger: true });
          if (!ok) return;
          await del(`/api/v1/daemonsets/${enc(name)}`);
          toast(t("apps.deleted", { name }));
          location.hash = "#/apps";
        }, "danger icon-only")),
      h("div", { class: "summary" },
        h("div", null, h("span", { class: "label" }, t("ds.computers")), h("b", null, `${s.ready} / ${s.desired}`)),
        h("div", null, h("span", { class: "label" }, t("ds.updated")), h("b", null, `${s.updated} / ${s.desired}`)),
        h("div", null, h("span", { class: "label" }, t("metrics.usage")), usageText(usageOf(pods, parseCPU, parseMem)))),
      tb);
  }
  draw();
  return { update: draw };
}
