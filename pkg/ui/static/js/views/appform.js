// Create / edit an app with a friendly form or a YAML editor.
import { post, put, del, get, enc } from "../api.js";
import { h, mount, button, splitCommand, joinCommand, parseKV, fmtKV, toast } from "../dom.js";
import { t } from "../i18n.js";
import { deployment, service, state } from "../state.js";
import { pageHeader, breadcrumb, errorBox } from "./common.js";

const NAME_RE = /^[a-z0-9]([-a-z0-9]*[a-z0-9])?$/;

export function render(root, { name }) {
  const editing = Boolean(name);
  const existing = editing ? deployment(name) : null;
  if (editing && !existing) {
    mount(root, breadcrumb(h("a", { href: "#/apps" }, t("nav.apps")), name), h("div", { class: "empty" }, t("apps.notFound")));
    return {};
  }
  const svc = editing ? service(name) : null;
  const startInYaml = location.hash.includes("?yaml");

  const formPane = h("div");
  const yamlPane = h("div");
  const modeBar = h("div", { class: "tabs" });
  const setMode = (mode) => {
    formPane.classList.toggle("hidden", mode !== "form");
    yamlPane.classList.toggle("hidden", mode !== "yaml");
    for (const b of modeBar.children) b.classList.toggle("active", b.dataset.mode === mode);
  };
  modeBar.append(
    h("button", { class: "tab", "data-mode": "form", onclick: () => setMode("form") }, t("form.modeForm")),
    h("button", { class: "tab", "data-mode": "yaml", onclick: () => setMode("yaml") }, t("form.modeYaml")));

  mount(root,
    breadcrumb(h("a", { href: "#/apps" }, t("nav.apps")), editing ? h("a", { href: `#/apps/${enc(name)}` }, name) : null, editing ? t("common.edit") : t("apps.new")),
    pageHeader(editing ? t("form.editTitle", { name }) : t("form.newTitle"), editing ? t("form.editSubtitle") : t("form.newSubtitle")),
    modeBar, formPane, yamlPane);

  buildForm(formPane, existing, svc);
  buildYaml(yamlPane, existing, svc);
  setMode(startInYaml ? "yaml" : "form");
  return {}; // forms are not re-rendered on cluster changes
}

// ------------------------------------------------------------ form mode

function modelFrom(d, svc) {
  if (!d) {
    return {
      name: "", command: "", workingDir: "", replicas: 1, listens: true, publishPort: "",
      env: [], health: "none", healthPath: "/", restartPolicy: "Always", cpu: "", memory: "",
      strategy: "RollingUpdate", nodeSelector: "", changeNote: "",
    };
  }
  const s = d.spec.template.spec;
  const probe = s.readinessProbe || s.livenessProbe;
  let health = "none";
  if (probe?.httpGet) health = "http";
  else if (probe?.tcpSocket) health = "tcp";
  else if (probe) health = "keep";
  return {
    name: d.metadata.name,
    command: joinCommand([...(s.command || []), ...(s.args || [])]),
    workingDir: s.workingDir || "",
    replicas: d.spec.replicas ?? 1,
    listens: (s.ports || []).length > 0,
    publishPort: svc?.spec.ports?.[0]?.port || "",
    env: (s.env || []).map((e) => ({ ...e })),
    health,
    healthPath: probe?.httpGet?.path || "/",
    restartPolicy: s.restartPolicy || "Always",
    cpu: s.resources?.requests?.cpu || "",
    memory: s.resources?.requests?.memory || "",
    strategy: d.spec.strategy?.type || "RollingUpdate",
    nodeSelector: fmtKV(s.nodeSelector),
    changeNote: "",
  };
}

function field(label, input, hint) {
  return h("label", { class: "field" }, h("span", { class: "field-label" }, label), input, hint ? h("span", { class: "hint" }, hint) : null);
}

function buildForm(pane, existing, svc) {
  const m = modelFrom(existing, svc);
  const errors = h("div");
  const bind = (key, attrs = {}) => h("input", {
    value: m[key], ...attrs,
    oninput: (e) => { m[key] = attrs.type === "checkbox" ? e.target.checked : e.target.value; onChange(); },
    onchange: (e) => { if (attrs.type === "checkbox") { m[key] = e.target.checked; onChange(); } },
  });
  const select = (key, options) => h("select", { onchange: (e) => { m[key] = e.target.value; onChange(); } },
    options.map(([v, label]) => h("option", { value: v, selected: m[key] === v }, label)));

  const envRows = h("div", { class: "env-rows" });
  const drawEnv = () => mount(envRows,
    m.env.map((e, i) => h("div", { class: "env-row" },
      h("input", { value: e.name, placeholder: "NAME", class: "mono", oninput: (ev) => { e.name = ev.target.value; } }),
      h("input", { value: e.value, placeholder: t("form.value"), class: "mono", oninput: (ev) => { e.value = ev.target.value; } }),
      h("button", { type: "button", class: "icon-btn", title: t("common.delete"), onclick: () => { m.env.splice(i, 1); drawEnv(); } }, "✕"))),
    button("+ " + t("form.addEnv"), () => { m.env.push({ name: "", value: "" }); drawEnv(); }, "small"));
  drawEnv();

  const healthPath = field(t("form.healthPath"), bind("healthPath", { placeholder: "/healthz" }));
  const portDependent = h("div");
  const publishField = field(t("form.publishPort"), bind("publishPort", { type: "number", min: 1, max: 65535, placeholder: "8080" }), t("form.publishPortHint"));
  const healthSelect = select("health", [
    ["none", t("form.healthNone")], ["http", t("form.healthHttp")], ["tcp", t("form.healthTcp")],
    ...(m.health === "keep" ? [["keep", t("form.healthKeep")]] : []),
  ]);

  function onChange() {
    healthPath.classList.toggle("hidden", m.health !== "http");
    portDependent.classList.toggle("hidden", !m.listens);
  }

  mount(portDependent, publishField,
    field(t("form.health"), healthSelect, t("form.healthHint")), healthPath);

  const submit = h("button", { class: "btn primary", type: "submit" }, existing ? t("form.save") : t("form.create"));
  const form = h("form", {
    class: "form",
    onsubmit: async (e) => {
      e.preventDefault();
      mount(errors);
      const problem = validate(m, existing);
      if (problem) return mount(errors, errorBox(problem));
      submit.disabled = true;
      try {
        await save(m, existing, svc);
        toast(existing ? t("form.saved") : t("form.created", { name: m.name }));
        location.hash = `#/apps/${enc(m.name)}`;
      } catch (err) {
        mount(errors, errorBox(err));
        errors.scrollIntoView({ behavior: "smooth", block: "center" });
      } finally {
        submit.disabled = false;
      }
    },
  },
    h("section", { class: "card" },
      h("h3", null, t("form.basics")),
      field(t("form.name"), bind("name", { required: true, readOnly: Boolean(existing), placeholder: "my-app", pattern: NAME_RE.source, class: "mono" }), existing ? t("form.nameFixed") : t("form.nameHint")),
      field(t("form.command"), bind("command", { required: true, class: "mono", placeholder: 'python app.py --port $(PORT)' }), t("form.commandHint")),
      field(t("form.workingDir"), bind("workingDir", { class: "mono", placeholder: state.info.os === "windows" ? "C:\\apps\\my-app" : "/home/me/my-app" }), t("form.workingDirHint")),
      field(t("form.replicas"), bind("replicas", { type: "number", min: 0, max: 100, required: true }), t("form.replicasHint"))),
    h("section", { class: "card" },
      h("h3", null, t("form.network")),
      h("label", { class: "check" }, bind("listens", { type: "checkbox", checked: m.listens }), t("form.listens")),
      h("p", { class: "hint" }, t("form.listensHint")),
      portDependent),
    h("section", { class: "card" },
      h("h3", null, t("form.env")),
      h("p", { class: "hint" }, t("form.envHint")),
      envRows),
    h("details", { class: "card", open: Boolean(existing && (m.cpu || m.memory || m.nodeSelector)) },
      h("summary", null, t("form.advanced")),
      field(t("form.restartPolicy"), select("restartPolicy", [["Always", t("form.restart.Always")], ["OnFailure", t("form.restart.OnFailure")], ["Never", t("form.restart.Never")]])),
      h("div", { class: "grid-2" },
        field(t("form.cpu"), bind("cpu", { placeholder: "250m", class: "mono" }), t("form.cpuHint")),
        field(t("form.memory"), bind("memory", { placeholder: "128Mi", class: "mono" }), t("form.memoryHint"))),
      field(t("form.strategy"), select("strategy", [["RollingUpdate", t("form.strategy.RollingUpdate")], ["Recreate", t("form.strategy.Recreate")]]), t("form.strategyHint")),
      field(t("form.nodeSelector"), bind("nodeSelector", { placeholder: "zone=a", class: "mono" }), t("form.nodeSelectorHint"))),
    existing ? h("section", { class: "card" }, field(t("form.changeNote"), bind("changeNote", { placeholder: t("form.changeNotePlaceholder") }), t("form.changeNoteHint"))) : null,
    errors,
    h("div", { class: "form-actions" }, submit, h("a", { class: "btn", href: existing ? `#/apps/${enc(existing.metadata.name)}` : "#/apps" }, t("common.cancel"))));
  mount(pane, form);
  onChange();
}

function validate(m, existing) {
  if (!existing && !NAME_RE.test(m.name)) return t("form.errName");
  if (!existing && deployment(m.name)) return t("form.errExists", { name: m.name });
  if (!splitCommand(m.command).length) return t("form.errCommand");
  if (m.health !== "none" && m.health !== "keep" && !m.listens) return t("form.errHealthPort");
  if (m.publishPort) {
    const port = Number(m.publishPort);
    if (!m.listens) return t("form.errPublishPort");
    if (!(port >= 1 && port <= 65535)) return t("form.errPort");
    const clash = state.services.find((s) => s.metadata.name !== m.name && s.spec.ports.some((p) => p.port === port));
    if (clash) return t("form.errPortUsed", { port, name: clash.metadata.name });
  }
  for (const e of m.env) {
    if (e.name && !/^[A-Za-z_][A-Za-z0-9_]*$/.test(e.name)) return t("form.errEnv", { name: e.name });
  }
  return null;
}

function buildDeployment(m, existing) {
  const d = existing ? structuredClone(existing) : {
    metadata: { name: m.name },
    spec: { template: { metadata: { labels: { app: m.name } }, spec: {} } },
  };
  d.apiVersion = "flotilla/v1";
  d.kind = "Deployment";
  delete d.status;
  delete d.metadata.resourceVersion; // last write wins
  const s = d.spec.template.spec;
  s.command = splitCommand(m.command);
  delete s.args;
  s.workingDir = m.workingDir || undefined;
  d.spec.replicas = Number(m.replicas);
  s.env = m.env.filter((e) => e.name.trim()).map((e) => ({ name: e.name.trim(), value: e.value }));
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
    s.livenessProbe = { ...handler, initialDelaySeconds: 10, periodSeconds: 5, failureThreshold: 3 };
  }
  s.restartPolicy = m.restartPolicy;
  s.resources = { requests: { cpu: m.cpu || undefined, memory: m.memory || undefined } };
  if (d.spec.strategy?.type !== m.strategy) d.spec.strategy = { type: m.strategy };
  const sel = parseKV(m.nodeSelector);
  s.nodeSelector = Object.keys(sel).length ? sel : undefined;
  if (m.changeNote.trim() || !existing) {
    d.metadata.annotations = { ...(d.metadata.annotations || {}), "flotilla.io/change-cause": m.changeNote.trim() || t("form.defaultChangeNote") };
  }
  return d;
}

async function save(m, existing, svc) {
  const d = buildDeployment(m, existing);
  if (existing) await put(`/api/v1/deployments/${enc(m.name)}`, d);
  else await post("/api/v1/deployments", d);

  const port = Number(m.publishPort);
  const labels = d.spec.template.metadata.labels || { app: m.name };
  if (port && m.listens) {
    const target = d.spec.template.spec.ports[0].name;
    const body = svc ? structuredClone(svc) : { metadata: { name: m.name }, spec: { selector: labels } };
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

function buildYaml(pane, existing, svc) {
  const area = h("textarea", {
    class: "code-editor", spellcheck: "false", rows: 26,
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
    Promise.all([get(`/api/v1/deployments/${enc(existing.metadata.name)}?format=manifest`), svc ? get(`/api/v1/services/${enc(svc.metadata.name)}?format=manifest`) : null])
      .then(([dy, sy]) => { area.value = sy ? `${dy}---\n${sy}` : dy; })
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
        const first = res.results.find((r) => r.kind === "Deployment");
        toast(t("form.applied"));
        location.hash = first ? `#/apps/${enc(first.name)}` : "#/apps";
      } catch (err) {
        const results = err.body?.results;
        mount(result, results ? h("div", { class: "alert bad" }, h("ul", null, results.map((r) =>
          h("li", null, `${r.kind} ${r.name}: `, r.error ? r.error : t("form.result." + r.action))))) : errorBox(err));
      } finally {
        apply.disabled = false;
      }
    },
  }, t("form.apply"));
  mount(pane,
    h("div", { class: "card" },
      h("p", { class: "hint" }, t("form.yamlHint")),
      area,
      result,
      h("div", { class: "form-actions" }, apply, h("a", { class: "btn", href: existing ? `#/apps/${enc(existing.metadata.name)}` : "#/apps" }, t("common.cancel")))));
}
