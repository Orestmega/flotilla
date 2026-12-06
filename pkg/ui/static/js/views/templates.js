// "New app" gallery: one-click templates for common programs.
import { post, enc } from "../api.js";
import { h, mount, busy, toast, splitCommand } from "../dom.js";
import { icon } from "../icons.js";
import { t } from "../i18n.js";
import { state, deployment, daemonset, cronjob, PROJECT_LABEL } from "../state.js";
import { pageHeader, breadcrumb, errorBox } from "./common.js";
import { setPreset } from "./appform.js";

const py = () => (state.info.os === "windows" ? "python" : "python3");

const TEMPLATES = [
  { id: "demo", icon: "play", color: "#3b82f6", action: "demo" },
  {
    id: "static", icon: "globe", color: "#06b6d4", name: "website",
    fields: [["folder", "folder", true], ["port", "8080", false, "number"]],
    build: (v) => app(v, [py(), "-m", "http.server", "$(PORT)", "--directory", v.folder], { port: v.port }),
  },
  {
    id: "python", icon: "python", color: "#eab308", name: "python-app",
    fields: [["folder", "folder", true], ["file", "app.py"], ["port", "8080", false, "number"]],
    build: (v) => app(v, [py(), v.file || "app.py"], { port: v.port, workingDir: v.folder }),
  },
  {
    id: "node", icon: "box", color: "#22c55e", name: "node-app",
    fields: [["folder", "folder", true], ["start", "npm start"], ["port", "3000", false, "number"]],
    build: (v) => app(v, splitCommand(v.start || "npm start"), { port: v.port, workingDir: v.folder }),
  },
  {
    id: "bot", icon: "send", color: "#0ea5e9", name: "telegram-bot",
    fields: [["folder", "folder", true], ["file", "bot.py"], ["token", "123456:ABC…", true, "password"]],
    build: (v) => [
      { kind: "Secret", resource: "secrets", body: { metadata: meta(v.name + "-secret"), data: { BOT_TOKEN: v.token } } },
      ...app(v, [py(), v.file || "bot.py"], { workingDir: v.folder, envFrom: [{ secretRef: { name: v.name + "-secret" } }] }),
    ],
  },
  {
    id: "git", icon: "git", color: "#f97316", name: "site",
    fields: [["repo", "https://github.com/user/site.git", true], ["branch", "main"], ["start", "npm start", true], ["build", "npm install"], ["port", "3000", false, "number"], ["auto", "", false, "checkbox"]],
    build: (v) => app(v, splitCommand(v.start), {
      port: v.port, slowStart: true,
      source: { git: { url: v.repo, branch: v.branch || undefined, build: v.build || undefined, pollIntervalSeconds: v.auto ? 60 : undefined } },
    }),
  },
  {
    id: "backup", icon: "calendar", color: "#a855f7", name: "backup",
    fields: [["source", "folder", true], ["dest", "folder", true], ["schedule", "@daily", false, "schedule"]],
    build: (v) => [{ kind: "CronJob", resource: "cronjobs", body: backupJob(v) }],
  },
  { id: "everynode", icon: "server", color: "#64748b", action: "daemonset" },
  { id: "blank", icon: "plus", color: "#71717a", action: "blank" },
  { id: "yaml", icon: "file", color: "#52525b", action: "yaml" },
];

function meta(name) {
  return { name, labels: state.project ? { [PROJECT_LABEL]: state.project } : undefined };
}

function app(v, command, { port, workingDir, envFrom, source, slowStart } = {}) {
  const labels = { app: v.name, ...(state.project ? { [PROJECT_LABEL]: state.project } : {}) };
  const ports = port ? [{ name: "http" }] : [];
  const probe = port ? { tcpSocket: { port: "http" } } : undefined;
  const objs = [{
    kind: "Deployment", resource: "deployments",
    body: {
      metadata: { ...meta(v.name), annotations: { "flotilla.io/change-cause": t("templates.created") } },
      spec: {
        replicas: 1,
        template: {
          metadata: { labels },
          spec: {
            command, workingDir: workingDir || undefined, ports, envFrom, source,
            readinessProbe: probe ? { ...probe, periodSeconds: 2 } : undefined,
            livenessProbe: probe ? { ...probe, initialDelaySeconds: slowStart ? 120 : 15, periodSeconds: 10, failureThreshold: 3 } : undefined,
          },
        },
      },
    },
  }];
  if (port) {
    objs.push({ kind: "Service", resource: "services", body: { metadata: meta(v.name), spec: { selector: { app: v.name }, ports: [{ name: "http", port: Number(port), targetPort: "http" }] } } });
  }
  return objs;
}

function backupJob(v) {
  const win = state.info.os === "windows";
  const command = win
    ? ["powershell", "-NoProfile", "-Command", `Compress-Archive -Path '${v.source}\\*' -DestinationPath ('${v.dest}\\backup-' + (Get-Date -Format yyyyMMdd-HHmmss) + '.zip')`]
    : ["sh", "-c", `mkdir -p '${v.dest}' && tar czf '${v.dest}'/backup-$(date +%Y%m%d-%H%M%S).tgz -C '${v.source}' .`];
  return {
    metadata: meta(v.name),
    spec: {
      schedule: v.schedule || "@daily",
      concurrencyPolicy: "Forbid",
      jobTemplate: { spec: { backoffLimit: 2, template: { metadata: { labels: { app: v.name } }, spec: { command, restartPolicy: "Never" } } } },
    },
  };
}

// ------------------------------------------------------------ gallery

export function render(root) {
  mount(root,
    breadcrumb(h("a", { href: "#/apps" }, t("nav.apps")), t("apps.new")),
    pageHeader(t("templates.title"), t("templates.subtitle")),
    h("div", { class: "templates" }, TEMPLATES.map((tpl) => h("button", {
      class: "template",
      onclick: (e) => choose(tpl, e.currentTarget),
    },
      h("div", { class: "t-icon", style: { background: tpl.color } }, icon(tpl.icon, 18)),
      h("div", { class: "t-title" }, t(`templates.${tpl.id}.title`)),
      h("div", { class: "t-desc" }, t(`templates.${tpl.id}.desc`))))));
  return {};
}

async function choose(tpl, btn) {
  switch (tpl.action) {
    case "demo":
      if (deployment("demo")) { location.hash = "#/apps/demo"; return; }
      await busy(btn, async () => {
        const res = await post("/api/v1/demo");
        toast(t("overview.demoStarted", { port: res.port }));
        location.hash = "#/apps/demo";
      });
      return;
    case "daemonset":
      setPreset({ kind: "DaemonSet" });
      location.hash = "#/apps/new/blank";
      return;
    case "blank":
      location.hash = "#/apps/new/blank";
      return;
    case "yaml":
      location.hash = "#/apps/new/blank?yaml";
      return;
    default:
      location.hash = `#/apps/new/${tpl.id}`;
  }
}

// ------------------------------------------------------------ template wizard

export function renderTemplate(root, { template }) {
  const tpl = TEMPLATES.find((x) => x.id === template && x.fields);
  if (!tpl) {
    location.hash = "#/apps/new";
    return {};
  }
  let name = tpl.name;
  for (let i = 2; deployment(name) || cronjob(name) || daemonset(name); i++) name = `${tpl.name}-${i}`;
  const values = { name };
  const errors = h("div");
  const input = (key, placeholder, required, type) => {
    if (type === "checkbox") {
      return h("label", { class: "check" }, h("input", { type: "checkbox", onchange: (e) => { values[key] = e.target.checked; } }), t(`templates.f.${key}`));
    }
    if (type === "schedule") {
      values[key] = "@daily";
      return h("label", { class: "field" }, h("span", { class: "field-label" }, t(`templates.f.${key}`)),
        h("select", { onchange: (e) => { values[key] = e.target.value; } },
          [["@hourly", t("cron.hourly")], ["@daily", t("cron.daily")], ["0 3 * * *", t("cron.dailyAt", { time: "03:00" })], ["@weekly", t("cron.weekly")]]
            .map(([v, l]) => h("option", { value: v }, l))));
    }
    if (placeholder && !["folder"].includes(placeholder) && !required && type !== "password") values[key] = placeholder;
    const el = h("input", {
      type: type || "text", required, class: type === "password" ? "" : "mono",
      placeholder: placeholder === "folder" ? (state.info.os === "windows" ? "C:\\Users\\me\\my-site" : "/home/me/my-site") : placeholder,
      value: values[key] || "",
      oninput: (e) => { values[key] = e.target.value; },
    });
    return h("label", { class: "field" }, h("span", { class: "field-label" }, t(`templates.f.${key}`)), el,
      h("span", { class: "hint" }, t(`templates.h.${tpl.id}.${key}`, {}, t(`templates.h.${key}`, {}, ""))));
  };
  const submit = h("button", { class: "btn primary", type: "submit" }, icon("rocket", 15), t("templates.create"));
  mount(root,
    breadcrumb(h("a", { href: "#/apps" }, t("nav.apps")), h("a", { href: "#/apps/new" }, t("apps.new")), t(`templates.${tpl.id}.title`)),
    pageHeader([h("div", { class: "t-icon", style: { background: tpl.color, width: "34px", height: "34px", borderRadius: "9px", display: "flex", alignItems: "center", justifyContent: "center", color: "#fff" } }, icon(tpl.icon, 18)), h("h1", null, t(`templates.${tpl.id}.title`))],
      t(`templates.${tpl.id}.long`, {}, t(`templates.${tpl.id}.desc`))),
    h("form", {
      class: "form",
      onsubmit: async (e) => {
        e.preventDefault();
        mount(errors);
        if (!/^[a-z0-9]([-a-z0-9]*[a-z0-9])?$/.test(values.name)) return mount(errors, errorBox(t("form.errName")));
        submit.disabled = true;
        try {
          const objs = tpl.build(values);
          for (const o of objs) {
            await post(`/api/v1/${o.resource}`, { apiVersion: "flotilla/v1", kind: o.kind, ...o.body });
          }
          toast(t("form.created", { name: values.name }));
          const main = objs.find((o) => o.kind === "Deployment" || o.kind === "CronJob");
          location.hash = main.kind === "CronJob" ? `#/cronjobs/${enc(values.name)}` : `#/apps/${enc(values.name)}`;
        } catch (err) {
          mount(errors, errorBox(err));
        } finally {
          submit.disabled = false;
        }
      },
    },
      h("section", { class: "card" },
        h("label", { class: "field" }, h("span", { class: "field-label" }, t("form.name")),
          h("input", { class: "mono", value: values.name, required: true, oninput: (e) => { values.name = e.target.value; } }), h("span", { class: "hint" }, t("form.nameHint"))),
        tpl.fields.map(([key, placeholder, required, type]) => input(key, placeholder, required, type))),
      errors,
      h("div", { class: "form-actions" }, submit, h("a", { class: "btn", href: "#/apps/new" }, t("common.cancel")))));
  return {};
}
