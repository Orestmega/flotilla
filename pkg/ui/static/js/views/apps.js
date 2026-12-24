// Apps (deployments and daemon sets): list and detail pages.
import { post, del, get, put, enc } from "../api.js";
import { h, mount, patch, age, dateTime, busy, toast, confirmDialog, copyButton, infoGrid, joinCommand, fmtKV, fmtCPU, fmtMem, pill, emptyState, avatar, iconButton, parseCPU, parseMem, allow } from "../dom.js";
import { icon } from "../icons.js";
import { t, fmtDuration } from "../i18n.js";
import {
  state, deployment, daemonset, appPods, appReplicaSets, appServices, appStatus, newestPods, readyCount, serviceURL, usageOf, autoscaler, podUsage, podStatus, podProblem, projOf, watchAudit,
} from "../state.js";
import {
  pageHeader, breadcrumb, appStatusPill, podStatusPill, readyDots, tabs, urlTab, eventsTable, activityList, openLogs, logsTab, metricsCard, usageText, totals, noMatches, notThere,
  addressLink, askAndDelete, serverText,
} from "./common.js";
import { historyTab } from "./history.js";
import { codeView } from "../code.js";

// ------------------------------------------------------------ list

export function renderList(root) {
  let query = "";
  const search = h("input", { type: "search", class: "search", placeholder: t("common.search"), "aria-label": t("common.search"), oninput: (e) => { query = e.target.value.trim().toLowerCase(); draw(); } });
  const sum = h("div", { class: "totals" });
  const toolbar = h("div", { class: "toolbar" }, search, sum);
  const body = h("div");
  mount(root,
    pageHeader(t("nav.apps"), t("apps.subtitle"),
      h("a", { class: "btn", href: "#/apps/new", can: ["create", "deployments"] }, icon("sparkles", 15), t("overview.templates")),
      h("a", { class: "btn primary", href: "#/apps/new/blank", can: ["create", "deployments"] }, icon("plus", 15), t("apps.new"))),
    toolbar, body);
  function draw() {
    const none = !state.deployments.length && !state.daemonsets.length;
    toolbar.classList.toggle("hidden", none);
    if (none) {
      patch(body, emptyState("apps", t("apps.empty"), t("apps.emptyHint"),
        h("a", { class: "btn primary", href: "#/apps/new", can: ["create", "deployments"] }, icon("sparkles", 15), t("overview.templates")),
        h("a", { class: "btn", href: "#/" }, icon("play", 15), t("overview.launchDemo"))));
      return;
    }
    const rows = [
      ...state.deployments.map((d) => ({ d, kind: "Deployment", href: `#/apps/${enc(d.metadata.name)}`, want: d.spec.replicas ?? 1, ready: readyCount(d) })),
      ...state.daemonsets.map((d) => ({ d, kind: "DaemonSet", href: `#/daemonsets/${enc(d.metadata.name)}`, want: d.status.desired, ready: readyCount(d, "DaemonSet") })),
    ].filter((r) => r.d.metadata.name.toLowerCase().includes(query));
    const allPods = rows.flatMap((r) => appPods(r.d.metadata.name, r.kind));
    patch(sum, totals(t("totals.apps", { n: rows.length, pods: allPods.length }), usageOf(allPods, parseCPU, parseMem)));
    if (!rows.length) {
      patch(body, noMatches(() => { search.value = query = ""; draw(); }));
      return;
    }
    patch(body, h("div", { class: "table-wrap" }, h("table", null,
      h("thead", null, h("tr", null, ["apps.name", "apps.status", "apps.instances", "metrics.usage", "apps.version", "apps.address", "apps.updated"].map((k) => h("th", null, t(k))))),
      h("tbody", null, rows.map(({ d, kind, href, want, ready }) => {
        const name = d.metadata.name;
        const pods = appPods(name, kind);
        const tags = [
          kind === "DaemonSet" ? h("span", { class: "tag" }, icon("server", 11), t("apps.everyNode")) : null,
          kind === "Deployment" && autoscaler(name) ? h("span", { class: "tag accent" }, icon("zap", 11), t("apps.autoscaled")) : null,
          d.spec.template.spec.source?.git ? h("span", { class: "tag" }, icon("git", 11), "Git") : null,
        ].filter(Boolean);
        return h("tr", { class: "clickable", "data-key": `${kind}/${name}`, onclick: (e) => { if (!e.target.closest("a")) location.hash = href; } },
          h("td", null, h("div", { class: "name-cell" }, avatar(name), h("div", null, h("a", { href, class: "strong" }, name), tags.length ? h("div", { class: "row small" }, tags) : null))),
          h("td", null, appStatusPill(d, kind)),
          h("td", { class: "nowrap" }, `${ready}/${want} `, readyDots(ready, want)),
          h("td", null, usageText(usageOf(pods, parseCPU, parseMem))),
          h("td", null, kind === "Deployment" && d.status.revision ? `v${d.status.revision}` : h("span", { class: "faint" }, "—")),
          h("td", null, kind === "Deployment" ? addressLinks(d) : h("span", { class: "faint" }, "—")),
          h("td", { class: "faint nowrap" }, age(kind === "Deployment" ? lastChange(d) : d.metadata.creationTimestamp)));
      })))));
  }
  draw();
  return { update: draw };
}

function addressLinks(d) {
  const links = appServices(d).flatMap((s) => s.spec.ports.map((p) => addressLink(p.port)));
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
    h("tbody", null, pods.map((p) => h("tr", { "data-key": p.metadata.name },
      h("td", { class: "mono give" }, h("a", { href: `#/pods/${enc(p.metadata.name)}`, class: "clip" }, p.metadata.name)),
      h("td", null, podStatusPill(p)),
      h("td", null, usageText(podUsage(p.metadata.name))),
      h("td", null, p.status.restartCount || h("span", { class: "faint" }, "0")),
      h("td", null, p.spec.nodeName ? h("a", { href: `#/nodes/${enc(p.spec.nodeName)}` }, p.spec.nodeName) : h("span", { class: "faint" }, t("pods.waiting"))),
      h("td", { class: "mono small nowrap" }, Object.values(p.status.ports || {}).map((port) => `${p.status.hostIP}:${port}`).join(", ") || h("span", { class: "faint" }, "—")),
      h("td", { class: "faint nowrap" }, age(p.metadata.creationTimestamp)),
      h("td", null, h("div", { class: "row-actions" }, iconButton("terminal", t("pods.logs"), () => openLogs(p.metadata.name), "small icon-only")))))));
}

/** "CPU 500m, memory 256Mi" the way the rest of the dashboard writes it. */
function resourcesText(r) {
  const req = r?.requests || {}, lim = r?.limits || {};
  const parts = [req.cpu ? `${fmtCPU(parseCPU(req.cpu))} CPU` : null, req.memory ? fmtMem(parseMem(req.memory)) : null].filter(Boolean);
  if (lim.memory) parts.push(`${t("form.limit")} ${fmtMem(parseMem(lim.memory))}`);
  return parts.join(" · ") || h("span", { class: "faint" }, t("ui.noReservation"));
}

function settingsCard(spec, extra = []) {
  const probe = spec.readinessProbe || spec.livenessProbe;
  const health = !probe ? t("form.healthNone")
    : probe.httpGet ? `HTTP GET ${probe.httpGet.path || "/"}` : probe.tcpSocket ? t("form.healthTcp") : t("form.healthExec", { cmd: joinCommand(probe.exec.command) });
  const g = spec.source?.git;
  const vols = (spec.volumes || []).map((v) => `${v.name} (${v.persistent ? t("form.vol.persistent") : v.emptyDir ? t("form.vol.temp") : v.hostPath ? v.hostPath : v.configMap ? t("form.volConfig", { name: v.configMap }) : t("form.volSecret", { name: v.secret })})`);
  const from = (spec.envFrom || []).map((e) => (e.configMapRef
    ? h("a", { class: "tag", href: `#/config/configmap/${enc(e.configMapRef.name)}` }, icon("file", 11), e.configMapRef.name)
    : h("a", { class: "tag", href: `#/config/secret/${enc(e.secretRef.name)}` }, icon("key", 11), e.secretRef.name)));
  return h("div", { class: "card" }, h("h3", null, icon("settings", 15), t("apps.settings")), infoGrid([
    [t("form.command"), h("code", null, joinCommand([...(spec.command || []), ...(spec.args || [])]))],
    g ? [t("form.source"), h("span", null, icon("git", 13), " ", g.url, g.branch ? ` (${g.branch})` : "")] : null,
    spec.workingDir ? [t("form.workingDir"), h("code", null, spec.workingDir)] : null,
    [t("form.ports"), (spec.ports || []).map((p) => p.name).join(", ")],
    [t("form.health"), health],
    [t("form.restartPolicy"), t("form.restart." + spec.restartPolicy)],
    [t("form.resources"), resourcesText(spec.resources)],
    vols.length ? [t("form.volumes"), vols.join(", ")] : null,
    from.length ? [t("form.envFrom"), h("div", { class: "chips" }, from)] : null,
    spec.nodeSelector ? [t("form.nodeSelector"), fmtKV(spec.nodeSelector)] : null,
    ...extra,
  ]));
}

function envCard(spec) {
  const ref = (e) => {
    const r = e.valueFrom.secretKeyRef || e.valueFrom.configMapKeyRef, secret = Boolean(e.valueFrom.secretKeyRef);
    return h("a", { class: "tag", href: `#/config/${secret ? "secret" : "configmap"}/${enc(r.name)}` }, icon(secret ? "key" : "file", 11), `${r.name}/${r.key}`);
  };
  return h("div", { class: "card" }, h("h3", null, icon("key", 15), t("form.env")),
    (spec.env || []).length ? h("table", { class: "compact" }, h("tbody", null, spec.env.map((e) => h("tr", null,
      h("td", { class: "mono nowrap" }, e.name),
      h("td", { class: "mono wrap" }, e.valueFrom ? ref(e) : e.value)))))
      : h("p", { class: "muted" }, t("form.noEnv")));
}

// ------------------------------------------------------------ deployment detail

export function renderDetail(root, { name }) {
  let activeTab = urlTab();
  const manifest = { rv: 0, text: "" }; // for the YAML tab
  const opened = performance.now();
  const releaseAudit = watchAudit(); // the events tab also shows who changed what
  const metrics = metricsCard(t("metrics.appUsage"), `/api/v1/metrics/deployments/${enc(name)}`);
  const logs = logsTab("deployments", name);

  function draw() {
    const d = deployment(name);
    if (!d) {
      patch(root, breadcrumb(h("a", { href: "#/apps" }, t("nav.apps")), name), notThere("apps", t("apps.notFound"), opened, draw, "#/apps"));
      return;
    }
    const want = d.spec.replicas ?? 1;
    const svcs = appServices(d);
    const hpa = autoscaler(name);
    const tb = tabs([
      ["overview", t("apps.tabOverview"), () => overviewTab(d), "home"],
      ["logs", t("pods.logs"), logs, "terminal"],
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
        allow("delete", "deployments", projOf(d)) && iconButton("trash", t("common.delete"), () => remove(d, svcs, hpa), "danger icon-only")),
      h("div", { class: "summary" },
        h("div", null, h("span", { class: "label" }, t("apps.instances")),
          h("div", { class: "scale" },
            hpa || !allow("update", "deployments", projOf(d)) ? null : iconButton("minus", t("ui.fewer"), (e) => scale(e.currentTarget, name, Math.max(0, want - 1)), "small icon-only"),
            h("b", null, `${readyCount(d)} / ${want}`),
            hpa ? h("span", { class: "tag accent" }, icon("zap", 11), t("apps.autoscaled")) : !allow("update", "deployments", projOf(d)) ? null : iconButton("plus", t("ui.oneMore"), (e) => scale(e.currentTarget, name, want + 1), "small icon-only"))),
        h("div", null, h("span", { class: "label" }, t("apps.version")), h("b", null, d.status.revision ? `v${d.status.revision}` : "—")),
        h("div", null, h("span", { class: "label" }, t("metrics.usage")), usageText(usageOf(appPods(name), parseCPU, parseMem))),
        h("div", null, h("span", { class: "label" }, t("apps.address")), h("div", null, addressLinks(d)))),
      rolloutBanner(d, () => root.querySelector('[data-tab="history"]').click()),
      tb);
  }

  function overviewTab(d) {
    const spec = d.spec.template.spec;
    const hpa = autoscaler(d.metadata.name);
    const g = spec.source?.git;
    const env = envCard(spec);
    return h("div", null,
      metrics.el,
      h("div", { class: "card" }, h("h3", null, icon("layers", 15), t("apps.instancesTitle")), instancesTable(appPods(d.metadata.name))),
      h("div", { class: "grid-2" }, settingsCard(spec, [
        [t("form.strategy"), t("form.strategy." + d.spec.strategy.type)],
        [t("apps.created"), dateTime(d.metadata.creationTimestamp)],
      ]), hpa || g ? h("div", { class: "stack" }, hpa ? autoscalerCard(hpa) : null, g ? gitCard(d, g) : null, env) : env));
  }

  function eventsTab(d) {
    const names = new Set([d.metadata.name, ...appPods(d.metadata.name).map((p) => p.metadata.name), ...appReplicaSets(d).map((r) => r.metadata.name)]);
    const evs = state.events.filter((e) => names.has(e.involvedObject.name) || e.involvedObject.name.startsWith(d.metadata.name + "-"));
    const actions = state.audit.filter((e) => e.resource === "deployments" && e.name === d.metadata.name);
    return h("div", { class: "card" }, activityList(evs, actions));
  }

  function yamlTab(d) {
    if (manifest.rv !== d.metadata.resourceVersion) loadManifest(d);
    return h("div", { class: "card" },
      h("div", { class: "row" }, h("p", { class: "muted spacer", style: { margin: 0 } }, t("apps.yamlHint")),
        copyButton(() => manifest.text),
        h("a", { class: "btn small", href: `#/apps/${enc(d.metadata.name)}/edit?yaml` }, icon("edit", 13), t("apps.editYaml"))),
      codeView(manifest.text || t("common.loading")));
  }

  // Loads the YAML again when the app has changed; until it is here, the old one stays.
  async function loadManifest(d) {
    const rv = manifest.rv = d.metadata.resourceVersion;
    const hpa = autoscaler(d.metadata.name);
    const objects = [["deployments", d], ...appServices(d).map((s) => ["services", s]), ...(hpa ? [["autoscalers", hpa]] : [])];
    let text, error;
    try {
      const parts = await Promise.all(objects.map(([kind, o]) => get(`/api/v1/${kind}/${enc(o.metadata.name)}?format=manifest`)));
      text = parts.join("---\n");
    } catch (e) {
      error = e;
    }
    if (manifest.rv !== rv) return; // the app has changed again, and a newer text is on its way
    manifest.text = error ? "# " + error.message : text;
    draw();
    if (error) manifest.rv = 0; // the next live update tries it again
  }

  draw();
  return { update: draw, destroy: () => { metrics.stop(); releaseAudit(); } };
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
      s.message ? [t("hpa.note"), serverText("span", "warn-text", s.message)] : null,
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
      [t("git.commit"), g.commit ? h("code", null, g.commit.slice(0, 7)) : d.status.gitError ? null : h("span", { class: "faint" }, t("git.resolving"))],
      [t("git.auto"), g.pollIntervalSeconds ? t("git.every", { d: fmtDuration(g.pollIntervalSeconds) }) : t("git.manual")],
      g.build ? [t("git.build"), h("code", null, g.build)] : null,
      d.status.gitError ? [t("git.error"), serverText("span", "warn-text", d.status.gitError.message)] : null,
    ]));
}

/**
 * An update in progress, code that is being fetched or built, or fewer ready
 * instances than there should be: what is going on, why, and where to look.
 */
function rolloutBanner(d, toHistory) {
  const status = appStatus(d);
  const fresh = newestPods(d), failing = fresh.find(podProblem), preparing = fresh.find((p) => podStatus(p) === "Preparing");
  const cls = { updating: "info", starting: preparing && "info", stuck: "warn", degraded: "warn", down: "bad" }[status];
  if (!cls) return null;

  const pods = appPods(d.metadata.name).filter((p) => podStatus(p) !== "Terminating");
  const old = pods.some((p) => !fresh.includes(p) && podStatus(p) === "Running");
  const want = d.spec.replicas ?? 1, ready = readyCount(d), rev = d.status.revision;
  const text = {
    updating: [t("apps.updating", { rev, updated: d.status.updatedReplicas, ready, want }), old && t("apps.updatingOld")],
    stuck: [t("apps.stuck", { rev }), old && t("apps.stuckOld")],
  }[status] || [t("apps.ready", { ready, want }), cls !== "info" && !failing && t("apps.degraded")];
  const said = failing ? podProblem(failing).detail : preparing?.status.message;
  // One mark per instance. They show the progress of an update, so the old
  // ones are not lit, unless they are what keeps the app running.
  const order = ["ready", "starting", ""];
  const mark = (p) => (!fresh.includes(p) && status !== "stuck" ? "" : podStatus(p) === "Running" ? "ready" : "starting");
  const marks = pods.map(mark).sort((a, b) => order.indexOf(a) - order.indexOf(b));
  while (marks.length < want) marks.push("");
  return h("div", { class: `banner ${cls}` },
    h("div", { class: "row" }, cls === "info" ? h("span", { class: "spinner" }) : icon("alert", 15),
      h("div", { class: "spacer" }, h("div", null, text.filter(Boolean).join(" ")), said ? serverText("div", "banner-why", said) : null),
      said && podStatus(failing || preparing) !== "Unschedulable" ? h("button", { class: "btn small", onclick: () => openLogs((failing || preparing).metadata.name) }, icon("terminal", 13), t("pods.logs")) : null,
      status === "stuck" ? h("button", { class: "btn small", onclick: toHistory }, icon("undo", 13), t("apps.tabHistory")) : null),
    marks.length > 1 ? h("div", { class: "rollout" }, marks.slice(0, 80).map((c) => h("i", { class: c }))) : null);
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

async function remove(d, svcs, hpa) {
  const name = d.metadata.name;
  const alsoSvc = svcs.length ? h("input", { type: "checkbox", checked: true }) : null;
  const ok = await confirmDialog({
    title: t("apps.deleteTitle"),
    message: t("apps.deleteConfirm", { name }),
    confirmLabel: t("common.delete"),
    danger: true,
    extra: alsoSvc ? h("label", { class: "check" }, alsoSvc, t("apps.deleteServices", { n: svcs.length, names: svcs.map((s) => s.metadata.name).join(", ") })) : null,
  });
  if (!ok) return;
  try {
    await del(`/api/v1/deployments/${enc(name)}`);
    if (hpa) await del(`/api/v1/autoscalers/${enc(hpa.metadata.name)}`).catch(() => {});
    if (alsoSvc?.checked) {
      for (const s of svcs) await del(`/api/v1/services/${enc(s.metadata.name)}`).catch(() => {});
    }
    toast(t("apps.deleted", { name }));
    location.replace("#/apps"); // "back" must not lead to an app that is gone
  } catch (e) {
    toast(e.message, "bad");
  }
}

// ------------------------------------------------------------ daemon set detail

export function renderDaemonSet(root, { name }) {
  let activeTab = urlTab();
  const opened = performance.now();
  const logs = logsTab("daemonsets", name);
  function draw() {
    const d = daemonset(name);
    if (!d) {
      patch(root, breadcrumb(h("a", { href: "#/apps" }, t("nav.apps")), name), notThere("apps", t("apps.notFound"), opened, draw, "#/apps"));
      return;
    }
    const s = d.status;
    const pods = appPods(name, "DaemonSet");
    const tb = tabs([
      ["overview", t("apps.tabOverview"), () => h("div", null,
        h("div", { class: "card" }, h("h3", null, icon("layers", 15), t("ds.perNode")), instancesTable(pods)),
        h("div", { class: "grid-2" }, settingsCard(d.spec.template.spec), envCard(d.spec.template.spec))), "home"],
      ["logs", t("pods.logs"), logs, "terminal"],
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
        allow("delete", "daemonsets", projOf(d)) && iconButton("trash", t("common.delete"), () => askAndDelete({
          title: t("apps.deleteTitle"), message: t("apps.deleteConfirm", { name }), path: `/api/v1/daemonsets/${enc(name)}`, said: t("apps.deleted", { name }), to: "#/apps",
        }), "danger icon-only")),
      h("div", { class: "summary" },
        h("div", null, h("span", { class: "label" }, t("ds.computers")), h("b", null, `${s.ready} / ${s.desired}`)),
        h("div", null, h("span", { class: "label" }, t("ds.updated")), h("b", null, `${s.updated} / ${s.desired}`)),
        h("div", null, h("span", { class: "label" }, t("metrics.usage")), usageText(usageOf(pods, parseCPU, parseMem)))),
      tb);
  }
  draw();
  return { update: draw };
}
