// Jobs (one-off runs) and cron jobs (scheduled tasks).
import { post, put, del, get, enc } from "../api.js";
import { h, mount, patch, age, dateTime, busy, toast, confirmDialog, infoGrid, joinCommand, splitCommand, emptyState, iconButton, pill, allow } from "../dom.js";
import { icon } from "../icons.js";
import { t } from "../i18n.js";
import { state, job, cronjob, appPods, PROJECT_LABEL, projOf } from "../state.js";
import { pageHeader, breadcrumb, tabs, eventsTable, jobStatusPill, podStatusPill, logViewer, errorBox, describeSchedule, openLogs } from "./common.js";

const NAME_RE = /^[a-z0-9]([-a-z0-9]*[a-z0-9])?$/;

function duration(j) {
  const s = j.status.startTime;
  if (!s) return "—";
  const end = j.status.completionTime ? new Date(j.status.completionTime) : new Date();
  const secs = Math.max(0, Math.round((end - new Date(s)) / 1000));
  return secs < 60 ? `${secs}s` : secs < 3600 ? `${Math.floor(secs / 60)}m ${secs % 60}s` : `${Math.floor(secs / 3600)}h ${Math.floor((secs % 3600) / 60)}m`;
}

function until(ts) {
  if (!ts) return "—";
  const s = Math.round((new Date(ts) - Date.now()) / 1000);
  if (s <= 0) return t("jobs.now");
  if (s < 60) return t("jobs.inS", { n: s });
  if (s < 3600) return t("jobs.inM", { n: Math.round(s / 60) });
  if (s < 86400) return t("jobs.inH", { n: Math.round(s / 3600) });
  return t("jobs.inD", { n: Math.round(s / 86400) });
}

function lastPod(j) {
  return appPods(j.metadata.name, "Job").sort((a, b) => new Date(b.metadata.creationTimestamp) - new Date(a.metadata.creationTimestamp))[0];
}

// ------------------------------------------------------------ list

export function renderList(root) {
  let active = location.hash.includes("?runs") ? "runs" : "scheduled";
  const body = h("div");
  mount(root,
    pageHeader(t("nav.jobs"), t("jobs.subtitle"),
      h("a", { class: "btn", href: "#/jobs/new", can: ["create", "jobs"] }, icon("play", 15), t("jobs.newJob")),
      h("a", { class: "btn primary", href: "#/cronjobs/new", can: ["create", "cronjobs"] }, icon("calendar", 15), t("jobs.newCron"))),
    body);
  function draw() {
    const tb = tabs([
      ["scheduled", `${t("jobs.scheduled")} · ${state.cronjobs.length}`, cronTable, "calendar"],
      ["runs", `${t("jobs.runs")} · ${state.jobs.length}`, jobTable, "play"],
    ], active, (k) => { active = k; draw(); });
    patch(body, tb);
  }
  draw();
  return { update: draw };
}

function cronTable() {
  if (!state.cronjobs.length) {
    return emptyState("calendar", t("jobs.noCron"), t("jobs.noCronHint"), h("a", { class: "btn primary", href: "#/cronjobs/new", can: ["create", "cronjobs"] }, icon("plus", 15), t("jobs.newCron")), h("a", { class: "btn", href: "#/apps/new/backup" }, icon("sparkles", 15), t("templates.backup.title")));
  }
  return h("div", { class: "table-wrap" }, h("table", null,
    h("thead", null, h("tr", null, ["jobs.name", "jobs.schedule", "jobs.lastRun", "jobs.nextRun", ""].map((k) => h("th", null, k ? t(k) : "")))),
    h("tbody", null, state.cronjobs.map((c) => h("tr", { class: "clickable", onclick: (e) => { if (!e.target.closest("a,button")) location.hash = `#/cronjobs/${enc(c.metadata.name)}`; } },
      h("td", null, h("a", { href: `#/cronjobs/${enc(c.metadata.name)}`, class: "strong" }, c.metadata.name), c.spec.suspend ? [" ", pill(t("jobs.paused"), "muted")] : null),
      h("td", null, h("div", null, describeSchedule(c.spec.schedule)), h("div", { class: "faint mono small" }, c.spec.schedule)),
      h("td", null, c.status.lastScheduleTime ? [age(c.status.lastScheduleTime), " ", c.status.lastResult ? pill(t("status.job." + c.status.lastResult), c.status.lastResult === "Complete" ? "ok" : "bad") : null] : h("span", { class: "faint" }, t("jobs.never"))),
      h("td", { class: "nowrap" }, c.spec.suspend ? "—" : until(c.status.nextScheduleTime)),
      h("td", { class: "right" }, iconButton("play", t("jobs.runNow"), (e) => runNow(e.currentTarget, c.metadata.name), "small")))))));
}

function jobTable() {
  const jobs = [...state.jobs].sort((a, b) => new Date(b.metadata.creationTimestamp) - new Date(a.metadata.creationTimestamp));
  if (!jobs.length) return emptyState("play", t("jobs.noJobs"), t("jobs.noJobsHint"), h("a", { class: "btn primary", href: "#/jobs/new", can: ["create", "jobs"] }, icon("play", 15), t("jobs.newJob")));
  return h("div", { class: "table-wrap" }, h("table", null,
    h("thead", null, h("tr", null, ["jobs.name", "jobs.status", "jobs.completions", "jobs.duration", "jobs.started", ""].map((k) => h("th", null, k ? t(k) : "")))),
    h("tbody", null, jobs.map((j) => {
      const owner = (j.metadata.ownerReferences || []).find((r) => r.kind === "CronJob");
      const p = lastPod(j);
      return h("tr", { class: "clickable", onclick: (e) => { if (!e.target.closest("a,button")) location.hash = `#/jobs/${enc(j.metadata.name)}`; } },
        h("td", null, h("a", { href: `#/jobs/${enc(j.metadata.name)}`, class: "strong mono" }, j.metadata.name), owner ? h("div", { class: "small faint" }, icon("calendar", 11), " ", owner.name) : null),
        h("td", null, jobStatusPill(j)),
        h("td", { class: "mono" }, `${j.status.succeeded}/${j.spec.completions}`),
        h("td", { class: "mono" }, duration(j)),
        h("td", { class: "faint nowrap" }, age(j.metadata.creationTimestamp)),
        h("td", { class: "right nowrap" }, p ? iconButton("terminal", t("pods.logs"), () => openLogs(p.metadata.name), "small") : null));
    }))));
}

async function runNow(btn, name) {
  await busy(btn, async () => {
    const res = await post(`/api/v1/cronjobs/${enc(name)}/run`);
    toast(t("jobs.startedToast", { name: res.job }));
  });
}

// ------------------------------------------------------------ cron job detail

export function renderCronJob(root, { name }) {
  function draw() {
    const c = cronjob(name);
    if (!c) return patch(root, breadcrumb(h("a", { href: "#/jobs" }, t("nav.jobs")), name), emptyState("calendar", t("jobs.notFound")));
    const spec = c.spec.jobTemplate.spec.template.spec;
    const runs = state.all.jobs.filter((j) => (j.metadata.ownerReferences || []).some((r) => r.uid === c.metadata.uid))
      .sort((a, b) => new Date(b.metadata.creationTimestamp) - new Date(a.metadata.creationTimestamp));
    patch(root,
      breadcrumb(h("a", { href: "#/jobs" }, t("nav.jobs")), name),
      pageHeader([h("h1", null, name), c.spec.suspend ? pill(t("jobs.paused"), "muted") : pill(t("jobs.activeSchedule"), "ok")], describeSchedule(c.spec.schedule),
        allow("create", "jobs", projOf(c)) && iconButton("play", t("jobs.runNow"), (e) => runNow(e.currentTarget, name), "primary"),
        allow("update", "cronjobs", projOf(c)) && iconButton(c.spec.suspend ? "play" : "pause", c.spec.suspend ? t("jobs.resume") : t("jobs.pause"), (e) => busy(e.currentTarget, async () => {
          const cur = await get(`/api/v1/cronjobs/${enc(name)}`);
          cur.spec.suspend = !cur.spec.suspend;
          delete cur.metadata.resourceVersion;
          await put(`/api/v1/cronjobs/${enc(name)}`, cur);
        })),
        h("a", { class: "btn", href: `#/cronjobs/${enc(name)}/edit`, can: ["update", "cronjobs", projOf(c)] }, icon("edit", 15), t("common.edit")),
        allow("delete", "cronjobs", projOf(c)) && iconButton("trash", "", async () => {
          if (!await confirmDialog({ title: t("jobs.deleteCron"), message: t("jobs.deleteCronConfirm", { name }), confirmLabel: t("common.delete"), danger: true })) return;
          await del(`/api/v1/cronjobs/${enc(name)}`);
          toast(t("apps.deleted", { name }));
          location.hash = "#/jobs";
        }, "danger icon-only")),
      h("div", { class: "summary" },
        h("div", null, h("span", { class: "label" }, t("jobs.schedule")), h("b", { class: "mono" }, c.spec.schedule)),
        h("div", null, h("span", { class: "label" }, t("jobs.nextRun")), h("b", null, c.spec.suspend ? "—" : until(c.status.nextScheduleTime))),
        h("div", null, h("span", { class: "label" }, t("jobs.lastRun")), h("b", null, c.status.lastScheduleTime ? age(c.status.lastScheduleTime) : t("jobs.never"))),
        h("div", null, h("span", { class: "label" }, t("jobs.lastSuccess")), h("b", null, c.status.lastSuccessfulTime ? age(c.status.lastSuccessfulTime) : "—"))),
      c.status.message ? h("div", { class: "alert warn" }, c.status.message) : null,
      h("div", { class: "card flush" },
        h("div", { class: "card-head", style: { padding: "16px 20px 0" } }, h("h3", null, icon("play", 15), t("jobs.history"))),
        runs.length ? h("table", null, h("tbody", null, runs.map((j) => {
          const p = lastPod(j);
          return h("tr", null,
            h("td", null, h("a", { href: `#/jobs/${enc(j.metadata.name)}`, class: "mono" }, j.metadata.name)),
            h("td", null, jobStatusPill(j)),
            h("td", { class: "mono" }, duration(j)),
            h("td", { class: "faint" }, age(j.metadata.creationTimestamp)),
            h("td", { class: "right" }, p ? iconButton("terminal", t("pods.logs"), () => openLogs(p.metadata.name), "small") : null));
        }))) : h("p", { class: "muted", style: { padding: "0 20px 16px" } }, t("jobs.noRunsYet"))),
      h("div", { class: "grid-2" },
        h("div", { class: "card" }, h("h3", null, icon("settings", 15), t("apps.settings")), infoGrid([
          [t("form.command"), h("code", null, joinCommand([...(spec.command || []), ...(spec.args || [])]))],
          spec.workingDir ? [t("form.workingDir"), h("code", null, spec.workingDir)] : null,
          [t("jobs.concurrency"), t("jobs.concurrency." + c.spec.concurrencyPolicy)],
          [t("jobs.retries"), c.spec.jobTemplate.spec.backoffLimit],
          [t("jobs.keep"), `${c.spec.successfulJobsHistoryLimit} / ${c.spec.failedJobsHistoryLimit}`],
        ])),
        h("div", { class: "card" }, h("h3", null, icon("activity", 15), t("apps.tabEvents")),
          eventsTable(state.events.filter((e) => e.involvedObject.name === name || e.involvedObject.name.startsWith(name + "-")), { compact: true, limit: 10 }))));
  }
  draw();
  return { update: draw };
}

// ------------------------------------------------------------ job detail

export function renderJob(root, { name }) {
  let viewer = null;
  let viewerPod = null;
  const logsBox = h("div");
  logsBox._keep = true; // keeps the live log stream across re-renders
  function draw() {
    const j = job(name);
    if (!j) return patch(root, breadcrumb(h("a", { href: "#/jobs?runs" }, t("nav.jobs")), name), emptyState("play", t("jobs.notFound")));
    const pods = appPods(name, "Job");
    const p = lastPod(j);
    if (p && p.metadata.name !== viewerPod) {
      viewer?.stop();
      viewer = logViewer(p.metadata.name);
      viewerPod = p.metadata.name;
      mount(logsBox, viewer.el);
    }
    const owner = (j.metadata.ownerReferences || []).find((r) => r.kind === "CronJob");
    patch(root,
      breadcrumb(h("a", { href: "#/jobs?runs" }, t("nav.jobs")), owner ? h("a", { href: `#/cronjobs/${enc(owner.name)}` }, owner.name) : null, name),
      pageHeader([h("h1", { class: "mono" }, name), jobStatusPill(j)], j.status.message || null,
        allow("create", "jobs", projOf(j)) && iconButton("refresh", t("jobs.rerun"), (e) => busy(e.currentTarget, async () => {
          const res = await post(`/api/v1/jobs/${enc(name)}/rerun`);
          toast(t("jobs.startedToast", { name: res.metadata.name }));
          location.hash = `#/jobs/${enc(res.metadata.name)}`;
        })),
        allow("delete", "jobs", projOf(j)) && iconButton("trash", "", async () => {
          if (!await confirmDialog({ title: t("jobs.deleteJob"), message: t("jobs.deleteJobConfirm", { name }), confirmLabel: t("common.delete"), danger: true })) return;
          await del(`/api/v1/jobs/${enc(name)}`);
          location.hash = "#/jobs?runs";
        }, "danger icon-only")),
      h("div", { class: "summary" },
        h("div", null, h("span", { class: "label" }, t("jobs.completions")), h("b", { class: "mono" }, `${j.status.succeeded}/${j.spec.completions}`)),
        h("div", null, h("span", { class: "label" }, t("jobs.failedAttempts")), h("b", { class: "mono" }, `${j.status.failed}/${j.spec.backoffLimit + 1}`)),
        h("div", null, h("span", { class: "label" }, t("jobs.duration")), h("b", { class: "mono" }, duration(j))),
        h("div", null, h("span", { class: "label" }, t("jobs.started")), h("b", null, j.status.startTime ? dateTime(j.status.startTime) : "—"))),
      h("div", { class: "card" }, h("h3", null, icon("terminal", 15), t("pods.logs"), p ? h("span", { class: "faint small mono" }, p.metadata.name) : null), p ? logsBox : h("p", { class: "muted" }, t("jobs.noPodYet"))),
      pods.length > 1 ? h("div", { class: "card" }, h("h3", null, icon("layers", 15), t("jobs.attempts")), h("table", null, h("tbody", null, pods.map((x) => h("tr", null,
        h("td", { class: "mono" }, h("a", { href: `#/pods/${enc(x.metadata.name)}` }, x.metadata.name)), h("td", null, podStatusPill(x)),
        h("td", { class: "mono" }, x.status.lastExitCode ?? "—"), h("td", { class: "faint" }, age(x.metadata.creationTimestamp))))))) : null,
      h("div", { class: "card" }, h("h3", null, icon("activity", 15), t("apps.tabEvents")),
        eventsTable(state.events.filter((e) => e.involvedObject.name === name || pods.some((x) => x.metadata.name === e.involvedObject.name)), { compact: true })));
  }
  draw();
  return { update: draw, destroy: () => viewer?.stop() };
}

// ------------------------------------------------------------ form

const SCHEDULES = [
  ["*/5 * * * *", "cron.everyNMinutes", { n: 5 }],
  ["@hourly", "cron.hourly"],
  ["0 3 * * *", "cron.dailyAt", { time: "03:00" }],
  ["0 9 * * 1-5", "cron.weekdaysAt", { time: "09:00" }],
  ["@weekly", "cron.weekly"],
  ["custom", "jobs.customSchedule"],
];

export function renderForm(root, { kind, name }) {
  const existing = name ? cronjob(name) : null;
  const isCron = kind === "CronJob";
  const spec = existing?.spec.jobTemplate.spec.template.spec;
  const m = {
    name: existing?.metadata.name || "",
    command: spec ? joinCommand([...(spec.command || []), ...(spec.args || [])]) : "",
    workingDir: spec?.workingDir || "",
    schedule: existing?.spec.schedule || "0 3 * * *",
    concurrency: existing?.spec.concurrencyPolicy || "Forbid",
    retries: existing?.spec.jobTemplate.spec.backoffLimit ?? 2,
    env: (spec?.env || []).filter((e) => !e.valueFrom).map((e) => `${e.name}=${e.value}`).join("\n"),
  };
  const preset = SCHEDULES.find((s) => s[0] === m.schedule) ? m.schedule : "custom";
  const errors = h("div");
  const customInput = h("input", { class: "mono", value: m.schedule, oninput: (e) => { m.schedule = e.target.value; preview(); } });
  const previewEl = h("span", { class: "hint" });
  const preview = () => { previewEl.textContent = "→ " + describeSchedule(m.schedule); };
  const customField = h("label", { class: "field" }, h("span", { class: "field-label" }, t("jobs.cronExpr")), customInput, previewEl);
  const scheduleSelect = h("select", {
    onchange: (e) => {
      if (e.target.value !== "custom") { m.schedule = e.target.value; customInput.value = m.schedule; }
      customField.classList.toggle("hidden", e.target.value !== "custom");
      preview();
    },
  }, SCHEDULES.map(([v, key, vars]) => h("option", { value: v, selected: v === preset }, t(key, vars || {}))));
  const inp = (key, attrs = {}) => h("input", { value: m[key], ...attrs, oninput: (e) => { m[key] = e.target.value; } });
  const fld = (label, el, hint) => h("label", { class: "field" }, h("span", { class: "field-label" }, label), el, hint ? h("span", { class: "hint" }, hint) : null);
  const submit = h("button", { class: "btn primary", type: "submit" }, icon("check", 15), existing ? t("form.save") : isCron ? t("jobs.createCron") : t("jobs.runJob"));

  mount(root,
    breadcrumb(h("a", { href: "#/jobs" }, t("nav.jobs")), existing ? name : isCron ? t("jobs.newCron") : t("jobs.newJob")),
    pageHeader(existing ? t("form.editTitle", { name }) : isCron ? t("jobs.newCron") : t("jobs.newJob"), isCron ? t("jobs.cronFormHint") : t("jobs.jobFormHint")),
    h("form", {
      class: "form",
      onsubmit: async (e) => {
        e.preventDefault();
        mount(errors);
        if (!existing && !NAME_RE.test(m.name)) return mount(errors, errorBox(t("form.errName")));
        if (!splitCommand(m.command).length) return mount(errors, errorBox(t("form.errCommand")));
        const env = m.env.split("\n").map((l) => l.trim()).filter(Boolean).map((l) => {
          const i = l.indexOf("=");
          return i > 0 ? { name: l.slice(0, i).trim(), value: l.slice(i + 1) } : { name: l, value: "" };
        });
        const podSpec = { ...(spec || {}), command: splitCommand(m.command), args: undefined, workingDir: m.workingDir || undefined, env: [...env, ...((spec?.env || []).filter((x) => x.valueFrom))], restartPolicy: spec?.restartPolicy || "Never" };
        const labels = state.project ? { [PROJECT_LABEL]: state.project } : undefined;
        submit.disabled = true;
        try {
          if (isCron) {
            const body = existing ? structuredClone(existing) : { metadata: { name: m.name, labels }, spec: { jobTemplate: { spec: { template: { metadata: { labels: { app: m.name } } } } } } };
            body.apiVersion = "flotilla/v1";
            body.kind = "CronJob";
            delete body.status;
            delete body.metadata.resourceVersion;
            body.spec.schedule = m.schedule.trim();
            body.spec.concurrencyPolicy = m.concurrency;
            body.spec.jobTemplate.spec.backoffLimit = Number(m.retries);
            body.spec.jobTemplate.spec.template.spec = podSpec;
            if (existing) await put(`/api/v1/cronjobs/${enc(name)}`, body);
            else await post("/api/v1/cronjobs", body);
            toast(t("form.saved"));
            location.hash = `#/cronjobs/${enc(body.metadata.name)}`;
          } else {
            await post("/api/v1/jobs", { apiVersion: "flotilla/v1", kind: "Job", metadata: { name: m.name, labels },
              spec: { backoffLimit: Number(m.retries), template: { metadata: { labels: { app: m.name } }, spec: podSpec } } });
            toast(t("jobs.startedToast", { name: m.name }));
            location.hash = `#/jobs/${enc(m.name)}`;
          }
        } catch (err) {
          mount(errors, errorBox(err));
        } finally {
          submit.disabled = false;
        }
      },
    },
      h("section", { class: "card" },
        h("h3", null, icon(isCron ? "calendar" : "play", 15), t("form.basics")),
        fld(t("form.name"), inp("name", { required: true, readOnly: Boolean(existing), class: "mono", placeholder: isCron ? "nightly-backup" : "import-data" }), t("form.nameHint")),
        fld(t("form.command"), inp("command", { required: true, class: "mono", placeholder: "python backup.py" }), t("jobs.commandHint")),
        fld(t("form.workingDir"), inp("workingDir", { class: "mono", placeholder: state.info.os === "windows" ? "C:\\scripts" : "/home/me/scripts" })),
        isCron ? fld(t("jobs.schedule"), scheduleSelect) : null,
        isCron ? customField : null),
      h("section", { class: "card" },
        h("h3", null, icon("settings", 15), t("form.advanced")),
        h("div", { class: "grid-2" },
          fld(t("jobs.retries"), inp("retries", { type: "number", min: 0, max: 20 }), t("jobs.retriesHint")),
          isCron ? fld(t("jobs.concurrency"), h("select", { onchange: (e) => { m.concurrency = e.target.value; } },
            ["Forbid", "Allow", "Replace"].map((v) => h("option", { value: v, selected: m.concurrency === v }, t("jobs.concurrency." + v))))) : null),
        fld(t("form.env"), h("textarea", { rows: 4, class: "mono", placeholder: "KEY=value", oninput: (e) => { m.env = e.target.value; } }, m.env), t("jobs.envHint"))),
      errors,
      h("div", { class: "form-actions" }, submit, h("a", { class: "btn", href: "#/jobs" }, t("common.cancel")))));
  customField.classList.toggle("hidden", preset !== "custom");
  preview();
  return {};
}
