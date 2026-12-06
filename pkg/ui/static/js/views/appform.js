// Create / edit an app (deployment or daemon set) with a form or YAML.
import { post, put, del, get, enc } from "../api.js";
import { h, mount, button, splitCommand, joinCommand, parseKV, fmtKV, toast } from "../dom.js";
import { icon } from "../icons.js";
import { t } from "../i18n.js";
import { deployment, daemonset, service, state, autoscaler, PROJECT_LABEL } from "../state.js";
import { pageHeader, breadcrumb, errorBox } from "./common.js";

const NAME_RE = /^[a-z0-9]([-a-z0-9]*[a-z0-9])?$/;
let preset = null;

/** Prefill the next "new app" form (used by templates). */
export function setPreset(model) { preset = model; }

export function render(root, { name, kind = "Deployment" }) {
  const editing = Boolean(name);
  const existing = editing ? (kind === "DaemonSet" ? daemonset(name) : deployment(name)) : null;
  const base = kind === "DaemonSet" ? "daemonsets" : "apps";
  if (editing && !existing) {
    mount(root, breadcrumb(h("a", { href: "#/apps" }, t("nav.apps")), name), h("div", { class: "empty" }, t("apps.notFound")));
    return {};
  }
  const svc = editing && kind === "Deployment" ? service(name) : null;
  const hpa = editing && kind === "Deployment" ? autoscaler(name) : null;
  const startInYaml = location.hash.includes("?yaml");

  const formPane = h("div");
  const yamlPane = h("div");
  const seg = h("div", { class: "segmented" });
  const setMode = (mode) => {
    formPane.classList.toggle("hidden", mode !== "form");
    yamlPane.classList.toggle("hidden", mode !== "yaml");
    for (const b of seg.children) b.classList.toggle("active", b.dataset.mode === mode);
  };
  seg.append(
    h("button", { "data-mode": "form", onclick: () => setMode("form") }, icon("edit", 14), t("form.modeForm")),
    h("button", { "data-mode": "yaml", onclick: () => setMode("yaml") }, icon("file", 14), t("form.modeYaml")));

  mount(root,
    breadcrumb(h("a", { href: "#/apps" }, t("nav.apps")), editing ? h("a", { href: `#/${base}/${enc(name)}` }, name) : null, editing ? t("common.edit") : t("apps.new")),
    pageHeader(editing ? t("form.editTitle", { name }) : t("form.newTitle"), editing ? t("form.editSubtitle") : t("form.newSubtitle"), seg),
    formPane, yamlPane);

  buildForm(formPane, existing, kind, svc, hpa);
  buildYaml(yamlPane, existing, kind, svc, hpa);
  setMode(startInYaml ? "yaml" : "form");
  return {};
}

// ------------------------------------------------------------ model

function modelFrom(d, kind, svc, hpa) {
  if (!d) {
    const m = {
      kind, name: "", command: "", workingDir: "", replicas: 1, listens: true, publishPort: "",
      env: [], envFrom: [], volumes: [], health: "none", healthPath: "/", restartPolicy: "Always",
      cpu: "", memory: "", memLimit: "", strategy: "RollingUpdate", nodeSelector: "", changeNote: "",
      source: "local", gitUrl: "", gitBranch: "main", gitSubdir: "", gitBuild: "", gitPoll: false,
      autoscale: false, minReplicas: 1, maxReplicas: 5, targetCPU: 70,
      project: state.project,
    };
    if (preset) Object.assign(m, preset);
    preset = null;
    return m;
  }
  const s = d.spec.template.spec;
  const probe = s.readinessProbe || s.livenessProbe;
  let health = "none";
  if (probe?.httpGet) health = "http";
  else if (probe?.tcpSocket) health = "tcp";
  else if (probe) health = "keep";
  const g = s.source?.git;
  return {
    kind,
    name: d.metadata.name,
    command: joinCommand([...(s.command || []), ...(s.args || [])]),
    workingDir: s.workingDir || "",
    replicas: d.spec.replicas ?? 1,
    listens: (s.ports || []).length > 0,
    publishPort: svc?.spec.ports?.[0]?.port || "",
    env: (s.env || []).map((e) => (e.valueFrom
      ? { name: e.name, type: e.valueFrom.secretKeyRef ? "secret" : "config", ref: (e.valueFrom.secretKeyRef || e.valueFrom.configMapKeyRef).name, key: (e.valueFrom.secretKeyRef || e.valueFrom.configMapKeyRef).key }
      : { name: e.name, type: "value", value: e.value || "" })),
    envFrom: (s.envFrom || []).map((e) => (e.configMapRef ? "configmap:" + e.configMapRef.name : "secret:" + e.secretRef.name)),
    volumes: (s.volumes || []).map((v) => ({
      name: v.name,
      type: v.persistent ? "persistent" : v.emptyDir ? "temp" : v.hostPath ? "host" : v.configMap ? "config" : "secret",
      value: v.hostPath || v.configMap || v.secret || "",
    })),
    health,
    healthPath: probe?.httpGet?.path || "/",
    restartPolicy: s.restartPolicy || "Always",
    cpu: s.resources?.requests?.cpu || "",
    memory: s.resources?.requests?.memory || "",
    memLimit: s.resources?.limits?.memory || "",
    strategy: d.spec.strategy?.type || "RollingUpdate",
    nodeSelector: fmtKV(s.nodeSelector),
    changeNote: "",
    source: g ? "git" : "local",
    gitUrl: g?.url || "", gitBranch: g?.branch || "", gitSubdir: g?.subdir || "", gitBuild: g?.build || "", gitPoll: Boolean(g?.pollIntervalSeconds),
    autoscale: Boolean(hpa), minReplicas: hpa?.spec.minReplicas || 1, maxReplicas: hpa?.spec.maxReplicas || 5, targetCPU: hpa?.spec.targetCPUPercent || 70,
    project: d.metadata.labels?.[PROJECT_LABEL] || "",
  };
}

function field(label, input, hint) {
  return h("label", { class: "field" }, h("span", { class: "field-label" }, label), input, hint ? h("span", { class: "hint" }, hint) : null);
}

function section(ico, title, ...children) {
  return h("section", { class: "card" }, h("h3", null, icon(ico, 15), title), children);
}

// ------------------------------------------------------------ form mode

function buildForm(pane, existing, kind, svc, hpa) {
  const m = modelFrom(existing, kind, svc, hpa);
  const errors = h("div");
  const bind = (key, attrs = {}) => {
    const el = h("input", { value: attrs.type === "checkbox" ? undefined : m[key], checked: attrs.type === "checkbox" ? m[key] : undefined, ...attrs });
    el.addEventListener(attrs.type === "checkbox" ? "change" : "input", (e) => { m[key] = attrs.type === "checkbox" ? e.target.checked : e.target.value; onChange(); });
    return el;
  };
  const select = (key, options) => h("select", { onchange: (e) => { m[key] = e.target.value; onChange(); } },
    options.map(([v, label]) => h("option", { value: v, selected: String(m[key]) === String(v) }, label)));
  const segmented = (key, options) => {
    const el = h("div", { class: "segmented" });
    const draw = () => mount(el, options.map(([v, label, ico]) => h("button", {
      type: "button", class: m[key] === v ? "active" : "",
      onclick: () => {
        m[key] = v;
        if (key === "kind" && !existing) { // different kinds have different sections
          preset = { ...m };
          buildForm(pane, null, v, svc, hpa);
          return;
        }
        draw();
        onChange();
      },
    }, ico ? icon(ico, 14) : null, label)));
    draw();
    return el;
  };

  // environment variables: literal values or references to secrets / config maps
  const envRows = h("div", { class: "kv-rows" });
  const refNames = (type) => (type === "secret" ? state.all.secrets : state.all.configmaps).map((o) => o.metadata.name);
  const drawEnv = () => mount(envRows,
    m.env.map((e, i) => h("div", { class: "kv-row three" },
      h("input", { value: e.name, placeholder: "NAME", class: "mono", oninput: (ev) => { e.name = ev.target.value; } }),
      h("select", { onchange: (ev) => { e.type = ev.target.value; drawEnv(); } },
        [["value", t("form.envValue")], ["secret", t("form.envSecret")], ["config", t("form.envConfig")]].map(([v, l]) => h("option", { value: v, selected: e.type === v }, l))),
      e.type === "value"
        ? h("input", { value: e.value || "", placeholder: t("form.value"), class: "mono", oninput: (ev) => { e.value = ev.target.value; } })
        : h("div", { class: "row", style: { flexWrap: "nowrap" } },
          h("select", { onchange: (ev) => { e.ref = ev.target.value; } }, h("option", { value: "" }, "—"), refNames(e.type).map((n) => h("option", { value: n, selected: e.ref === n }, n))),
          h("input", { value: e.key || "", placeholder: t("form.key"), class: "mono", oninput: (ev) => { e.key = ev.target.value; } })),
      h("button", { type: "button", class: "icon-btn", title: t("common.delete"), onclick: () => { m.env.splice(i, 1); drawEnv(); } }, icon("x", 15)))),
    button("+ " + t("form.addEnv"), () => { m.env.push({ name: "", type: "value", value: "" }); drawEnv(); }, "small"));
  drawEnv();

  const envFromBox = h("div", { class: "row" });
  const drawEnvFrom = () => mount(envFromBox,
    [...state.all.configmaps.map((c) => ["configmap:" + c.metadata.name, "file", c.metadata.name]), ...state.all.secrets.map((s) => ["secret:" + s.metadata.name, "key", s.metadata.name])]
      .map(([v, ico, label]) => h("label", { class: `tag ${m.envFrom.includes(v) ? "accent" : ""}`, style: { cursor: "pointer", padding: "3px 8px" } },
        h("input", { type: "checkbox", checked: m.envFrom.includes(v), style: { display: "none" }, onchange: (ev) => { m.envFrom = ev.target.checked ? [...m.envFrom, v] : m.envFrom.filter((x) => x !== v); drawEnvFrom(); } }),
        icon(ico, 12), label)),
    !state.all.configmaps.length && !state.all.secrets.length ? h("span", { class: "hint" }, t("form.noConfigs"), " ", h("a", { href: "#/config/new" }, t("config.new"))) : null);
  drawEnvFrom();

  const volRows = h("div", { class: "kv-rows" });
  const drawVols = () => mount(volRows,
    m.volumes.map((v, i) => h("div", { class: "kv-row three" },
      h("input", { value: v.name, placeholder: "data", class: "mono", oninput: (ev) => { v.name = ev.target.value; } }),
      h("select", { onchange: (ev) => { v.type = ev.target.value; drawVols(); } },
        [["persistent", t("form.vol.persistent")], ["temp", t("form.vol.temp")], ["host", t("form.vol.host")], ["config", t("form.vol.config")], ["secret", t("form.vol.secret")]]
          .map(([val, l]) => h("option", { value: val, selected: v.type === val }, l))),
      ["persistent", "temp"].includes(v.type) ? h("span", { class: "hint" }, `$(FLOTILLA_VOLUME_${(v.name || "NAME").toUpperCase().replace(/-/g, "_")})`)
        : v.type === "host" ? h("input", { value: v.value, placeholder: "C:\\data", class: "mono", oninput: (ev) => { v.value = ev.target.value; } })
        : h("select", { onchange: (ev) => { v.value = ev.target.value; } }, h("option", { value: "" }, "—"), refNames(v.type === "secret" ? "secret" : "config").map((n) => h("option", { value: n, selected: v.value === n }, n))),
      h("button", { type: "button", class: "icon-btn", onclick: () => { m.volumes.splice(i, 1); drawVols(); } }, icon("x", 15)))),
    button("+ " + t("form.addVolume"), () => { m.volumes.push({ name: "data", type: "persistent", value: "" }); drawVols(); }, "small"));
  drawVols();

  const healthPath = field(t("form.healthPath"), bind("healthPath", { placeholder: "/healthz" }));
  const portDependent = h("div");
  const gitBox = h("div");
  const localBox = h("div");
  const autoscaleBox = h("div", { class: "grid-3" },
    field(t("hpa.min"), bind("minReplicas", { type: "number", min: 1, max: 100 })),
    field(t("hpa.max"), bind("maxReplicas", { type: "number", min: 1, max: 100 })),
    field(t("hpa.targetCPU"), bind("targetCPU", { type: "number", min: 1, max: 1000 }), t("hpa.targetHint")));
  const replicasField = field(t("form.replicas"), bind("replicas", { type: "number", min: 0, max: 100, required: true }), t("form.replicasHint"));

  function onChange() {
    healthPath.classList.toggle("hidden", m.health !== "http");
    portDependent.classList.toggle("hidden", !m.listens);
    gitBox.classList.toggle("hidden", m.source !== "git");
    localBox.classList.toggle("hidden", m.source === "git");
    autoscaleBox.classList.toggle("hidden", !m.autoscale);
    replicasField.classList.toggle("hidden", m.autoscale || m.kind === "DaemonSet");
  }

  mount(portDependent,
    m.kind === "Deployment" ? field(t("form.publishPort"), bind("publishPort", { type: "number", min: 1, max: 65535, placeholder: "8080" }), t("form.publishPortHint")) : null,
    field(t("form.health"), select("health", [["none", t("form.healthNone")], ["http", t("form.healthHttp")], ["tcp", t("form.healthTcp")], ...(m.health === "keep" ? [["keep", t("form.healthKeep")]] : [])]), t("form.healthHint")),
    healthPath);
  mount(gitBox,
    field(t("git.repo"), bind("gitUrl", { class: "mono", placeholder: "https://github.com/user/site.git" }), t("git.repoHint")),
    h("div", { class: "grid-2" },
      field(t("git.branch"), bind("gitBranch", { class: "mono", placeholder: "main" })),
      field(t("git.subdir"), bind("gitSubdir", { class: "mono", placeholder: "web" }), t("git.subdirHint"))),
    field(t("git.build"), bind("gitBuild", { class: "mono", placeholder: "npm install" }), t("git.buildHint")),
    h("label", { class: "check" }, bind("gitPoll", { type: "checkbox" }), t("git.autoDeploy")));
  mount(localBox, field(t("form.workingDir"), bind("workingDir", { class: "mono", placeholder: state.info.os === "windows" ? "C:\\apps\\my-app" : "/home/me/my-app" }), t("form.workingDirHint")));

  const submit = h("button", { class: "btn primary", type: "submit" }, icon("check", 15), existing ? t("form.save") : t("form.create"));
  const form = h("form", {
    class: "form",
    onsubmit: async (e) => {
      e.preventDefault();
      mount(errors);
      const problem = validate(m, existing);
      if (problem) return mount(errors, errorBox(problem));
      submit.disabled = true;
      try {
        await save(m, existing, svc, hpa);
        toast(existing ? t("form.saved") : t("form.created", { name: m.name }));
        location.hash = `#/${m.kind === "DaemonSet" ? "daemonsets" : "apps"}/${enc(m.name)}`;
      } catch (err) {
        mount(errors, errorBox(err));
        errors.scrollIntoView({ behavior: "smooth", block: "center" });
      } finally {
        submit.disabled = false;
      }
    },
  },
    section("box", t("form.basics"),
      !existing ? field(t("form.kind"), segmented("kind", [["Deployment", t("form.kindApp"), "apps"], ["DaemonSet", t("form.kindDaemon"), "server"]]), t("form.kindHint")) : null,
      field(t("form.name"), bind("name", { required: true, readOnly: Boolean(existing), placeholder: "my-app", pattern: NAME_RE.source, class: "mono" }), existing ? t("form.nameFixed") : t("form.nameHint")),
      field(t("form.source"), segmented("source", [["local", t("form.sourceLocal"), "folder"], ["git", t("form.sourceGit"), "git"]])),
      gitBox,
      field(t("form.command"), bind("command", { required: true, class: "mono", placeholder: "python app.py --port $(PORT)" }), t("form.commandHint")),
      localBox,
      replicasField,
      state.projects.length ? field(t("projects.project"), select("project", [["", t("projects.none")], ...state.projects.map((p) => [p.metadata.name, p.metadata.name])])) : null),
    section("globe", t("form.network"),
      h("label", { class: "check" }, bind("listens", { type: "checkbox" }), t("form.listens")),
      h("p", { class: "hint" }, t("form.listensHint")),
      portDependent),
    section("key", t("form.env"),
      h("p", { class: "hint" }, t("form.envHint")),
      envRows,
      h("div", { class: "field", style: { marginTop: "16px", marginBottom: 0 } }, h("span", { class: "field-label" }, t("form.envFrom")), h("span", { class: "hint" }, t("form.envFromHint")), envFromBox)),
    m.kind === "Deployment" ? section("zap", t("hpa.title"),
      h("label", { class: "check" }, bind("autoscale", { type: "checkbox" }), t("hpa.enable")),
      h("p", { class: "hint" }, t("hpa.formHint")),
      autoscaleBox) : null,
    h("details", { class: "card", open: Boolean(existing && (m.cpu || m.memory || m.memLimit || m.nodeSelector || m.volumes.length)) },
      h("summary", null, icon("chevronRight", 15), t("form.advanced")),
      field(t("form.volumes"), volRows, t("form.volumesHint")),
      field(t("form.restartPolicy"), select("restartPolicy", [["Always", t("form.restart.Always")], ["OnFailure", t("form.restart.OnFailure")], ["Never", t("form.restart.Never")]])),
      h("div", { class: "grid-3" },
        field(t("form.cpu"), bind("cpu", { placeholder: "250m", class: "mono" }), t("form.cpuHint")),
        field(t("form.memory"), bind("memory", { placeholder: "128Mi", class: "mono" }), t("form.memoryHint")),
        field(t("form.memLimit"), bind("memLimit", { placeholder: "512Mi", class: "mono" }), t("form.memLimitHint"))),
      m.kind === "Deployment" ? field(t("form.strategy"), select("strategy", [["RollingUpdate", t("form.strategy.RollingUpdate")], ["Recreate", t("form.strategy.Recreate")]]), t("form.strategyHint")) : null,
      field(t("form.nodeSelector"), bind("nodeSelector", { placeholder: "zone=a", class: "mono" }), t("form.nodeSelectorHint"))),
    existing && m.kind === "Deployment" ? section("edit", t("form.changeNote"), field("", bind("changeNote", { placeholder: t("form.changeNotePlaceholder") }), t("form.changeNoteHint"))) : null,
    errors,
    h("div", { class: "form-actions" }, submit, h("a", { class: "btn", href: existing ? `#/${m.kind === "DaemonSet" ? "daemonsets" : "apps"}/${enc(existing.metadata.name)}` : "#/apps" }, t("common.cancel"))));
  mount(pane, form);
  onChange();
}

function validate(m, existing) {
  if (!existing && !NAME_RE.test(m.name)) return t("form.errName");
  if (!existing && (deployment(m.name) || daemonset(m.name))) return t("form.errExists", { name: m.name });
  if (!splitCommand(m.command).length) return t("form.errCommand");
  if (m.source === "git" && !m.gitUrl.trim()) return t("git.errRepo");
  if (m.health !== "none" && m.health !== "keep" && !m.listens) return t("form.errHealthPort");
  if (m.publishPort) {
    const port = Number(m.publishPort);
    if (!m.listens) return t("form.errPublishPort");
    if (!(port >= 1 && port <= 65535)) return t("form.errPort");
    const clash = state.all.services.find((s) => s.metadata.name !== m.name && s.spec.ports.some((p) => p.port === port));
    if (clash) return t("form.errPortUsed", { port, name: clash.metadata.name });
  }
  for (const e of m.env) {
    if (e.name && !/^[A-Za-z_][A-Za-z0-9_]*$/.test(e.name)) return t("form.errEnv", { name: e.name });
    if (e.name && e.type !== "value" && (!e.ref || !e.key)) return t("form.errEnvRef", { name: e.name });
  }
  for (const v of m.volumes) {
    if (!/^[a-z0-9]([-a-z0-9]*[a-z0-9])?$/.test(v.name)) return t("form.errVolume", { name: v.name });
    if (["host", "config", "secret"].includes(v.type) && !v.value) return t("form.errVolumeValue", { name: v.name });
  }
  if (m.autoscale && !(Number(m.minReplicas) >= 1 && Number(m.maxReplicas) >= Number(m.minReplicas))) return t("hpa.errRange");
  return null;
}

function buildWorkload(m, existing) {
  const d = existing ? structuredClone(existing) : {
    metadata: { name: m.name },
    spec: { template: { metadata: { labels: { app: m.name } }, spec: {} } },
  };
  d.apiVersion = "flotilla/v1";
  d.kind = m.kind;
  delete d.status;
  delete d.metadata.resourceVersion; // last write wins
  d.metadata.labels = { ...(d.metadata.labels || {}) };
  d.spec.template.metadata.labels = { ...(d.spec.template.metadata.labels || {}) };
  for (const labels of [d.metadata.labels, d.spec.template.metadata.labels]) {
    if (m.project) labels[PROJECT_LABEL] = m.project;
    else delete labels[PROJECT_LABEL];
  }
  if (m.kind === "Deployment" && existing) {
    // the selector is immutable and must keep matching the template
    for (const [k, v] of Object.entries(existing.spec.selector || {})) d.spec.template.metadata.labels[k] = v;
  }
  const s = d.spec.template.spec;
  s.command = splitCommand(m.command);
  delete s.args;
  if (m.source === "git") {
    const prev = existing?.spec.template.spec.source?.git;
    const sameRepo = prev && prev.url === m.gitUrl.trim() && (prev.branch || "") === m.gitBranch.trim();
    s.source = { git: {
      url: m.gitUrl.trim(), branch: m.gitBranch.trim() || undefined, subdir: m.gitSubdir.trim() || undefined, build: m.gitBuild.trim() || undefined,
      pollIntervalSeconds: m.gitPoll ? 60 : undefined, commit: sameRepo ? prev.commit : undefined,
    } };
    s.workingDir = undefined;
  } else {
    delete s.source;
    s.workingDir = m.workingDir || undefined;
  }
  if (m.kind === "Deployment") d.spec.replicas = m.autoscale ? (existing?.spec.replicas ?? Number(m.minReplicas)) : Number(m.replicas);
  s.env = m.env.filter((e) => e.name.trim()).map((e) => (e.type === "value"
    ? { name: e.name.trim(), value: e.value }
    : { name: e.name.trim(), valueFrom: { [e.type === "secret" ? "secretKeyRef" : "configMapKeyRef"]: { name: e.ref, key: e.key } } }));
  s.envFrom = m.envFrom.map((v) => {
    const [type, name] = v.split(":");
    return type === "secret" ? { secretRef: { name } } : { configMapRef: { name } };
  });
  s.volumes = m.volumes.map((v) => {
    const vol = { name: v.name };
    if (v.type === "persistent") vol.persistent = {};
    else if (v.type === "temp") vol.emptyDir = {};
    else if (v.type === "host") vol.hostPath = v.value;
    else if (v.type === "config") vol.configMap = v.value;
    else vol.secret = v.value;
    return vol;
  });
  if (m.listens) {
    if (!(s.ports || []).length) s.ports = [{ name: "http" }];
  } else {
    s.ports = [];
  }
  const port = s.ports[0]?.name;
  if (m.health === "none") {
    delete s.readinessProbe;
    delete s.livenessProbe;
  } else if (m.health !== "keep") {
    const handler = m.health === "http" ? { httpGet: { path: m.healthPath || "/", port } } : { tcpSocket: { port } };
    s.readinessProbe = { ...handler, periodSeconds: 2 };
    s.livenessProbe = { ...handler, initialDelaySeconds: m.source === "git" ? 60 : 10, periodSeconds: 5, failureThreshold: 3 };
  }
  s.restartPolicy = m.restartPolicy;
  s.resources = { requests: { cpu: m.cpu || undefined, memory: m.memory || undefined }, limits: { memory: m.memLimit || undefined } };
  if (m.kind === "Deployment" && d.spec.strategy?.type !== m.strategy) d.spec.strategy = { type: m.strategy };
  const sel = parseKV(m.nodeSelector);
  s.nodeSelector = Object.keys(sel).length ? sel : undefined;
  if (m.kind === "Deployment" && (m.changeNote.trim() || !existing)) {
    d.metadata.annotations = { ...(d.metadata.annotations || {}), "flotilla.io/change-cause": m.changeNote.trim() || t("form.defaultChangeNote") };
  }
  return d;
}

async function save(m, existing, svc, hpa) {
  const d = buildWorkload(m, existing);
  const resource = m.kind === "DaemonSet" ? "daemonsets" : "deployments";
  if (existing) await put(`/api/v1/${resource}/${enc(m.name)}`, d);
  else await post(`/api/v1/${resource}`, d);
  if (m.kind !== "Deployment") return;

  const port = Number(m.publishPort);
  const labels = { ...d.spec.template.metadata.labels };
  delete labels[PROJECT_LABEL];
  const meta = (name) => ({ name, labels: m.project ? { [PROJECT_LABEL]: m.project } : undefined });
  if (port && m.listens) {
    const target = d.spec.template.spec.ports[0].name;
    const body = svc ? structuredClone(svc) : { metadata: meta(m.name), spec: { selector: labels } };
    body.apiVersion = "flotilla/v1";
    body.kind = "Service";
    delete body.status;
    delete body.metadata.resourceVersion;
    body.spec.ports = [{ name: target, port, targetPort: target }];
    if (svc) await put(`/api/v1/services/${enc(m.name)}`, body);
    else await post("/api/v1/services", body);
  } else if (svc && existing) {
    await del(`/api/v1/services/${enc(svc.metadata.name)}`);
  }

  if (m.autoscale) {
    const body = { apiVersion: "flotilla/v1", kind: "Autoscaler", metadata: meta(m.name),
      spec: { target: m.name, minReplicas: Number(m.minReplicas), maxReplicas: Number(m.maxReplicas), targetCPUPercent: Number(m.targetCPU) } };
    if (hpa) await put(`/api/v1/autoscalers/${enc(hpa.metadata.name)}`, body);
    else await post("/api/v1/autoscalers", body);
  } else if (hpa) {
    await del(`/api/v1/autoscalers/${enc(hpa.metadata.name)}`);
  }
}

// ------------------------------------------------------------ YAML mode

const TEMPLATE = `# Describe your app here. Lines starting with # are comments.
apiVersion: flotilla/v1
kind: Deployment
metadata:
  name: my-app
spec:
  replicas: 2
  template:
    spec:
      command: ["python", "-m", "http.server", "$(PORT)"]
      ports:
        - name: http
      readinessProbe:
        tcpSocket: {port: http}
---
apiVersion: flotilla/v1
kind: Service
metadata:
  name: my-app
spec:
  selector:
    app: my-app
  ports:
    - name: http
      port: 8080
`;

function buildYaml(pane, existing, kind, svc, hpa) {
  const area = h("textarea", {
    class: "code-editor", spellcheck: "false", rows: 28,
    onkeydown: (e) => {
      if (e.key === "Tab") {
        e.preventDefault();
        const { selectionStart: s, selectionEnd: end, value } = area;
        area.value = value.slice(0, s) + "  " + value.slice(end);
        area.selectionStart = area.selectionEnd = s + 2;
      }
    },
  });
  area.value = existing ? t("common.loading") : TEMPLATE;
  if (existing) {
    const resource = kind === "DaemonSet" ? "daemonsets" : "deployments";
    Promise.all([
      get(`/api/v1/${resource}/${enc(existing.metadata.name)}?format=manifest`),
      svc ? get(`/api/v1/services/${enc(svc.metadata.name)}?format=manifest`) : null,
      hpa ? get(`/api/v1/autoscalers/${enc(hpa.metadata.name)}?format=manifest`) : null,
    ]).then((parts) => { area.value = parts.filter(Boolean).join("---\n"); })
      .catch((e) => { area.value = "# " + e.message; });
  }
  const result = h("div");
  const apply = h("button", {
    class: "btn primary",
    onclick: async () => {
      mount(result);
      apply.disabled = true;
      try {
        const res = await post("/api/v1/apply", area.value, { contentType: "application/yaml" });
        const first = res.results.find((r) => r.kind === "Deployment" || r.kind === "DaemonSet");
        toast(t("form.applied"));
        location.hash = first ? `#/${first.kind === "DaemonSet" ? "daemonsets" : "apps"}/${enc(first.name)}` : "#/apps";
      } catch (err) {
        const results = err.body?.results;
        mount(result, results ? h("div", { class: "alert bad" }, h("ul", null, results.map((r) =>
          h("li", null, `${r.kind} ${r.name}: `, r.error ? r.error : t("form.result." + r.action))))) : errorBox(err));
      } finally {
        apply.disabled = false;
      }
    },
  }, icon("check", 15), t("form.apply"));
  mount(pane,
    h("div", { class: "card" },
      h("p", { class: "hint" }, t("form.yamlHint")),
      area,
      result,
      h("div", { class: "row" }, apply, h("a", { class: "btn", href: existing ? `#/${kind === "DaemonSet" ? "daemonsets" : "apps"}/${enc(existing.metadata.name)}` : "#/apps" }, t("common.cancel")))));
}

