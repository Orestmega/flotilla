// Components shared by several pages.
import { h, mount, patch, pill, age, button, toast, modal, dateTime, parseCPU, parseMem, fmtCPU, fmtMem, avatar } from "../dom.js";
import { icon } from "../icons.js";
import { areaChart } from "../charts.js";
import { t } from "../i18n.js";
import { appStatus, dsStatus, podStatus, podOwner, ownerHref } from "../state.js";
import { get, enc } from "../api.js";

export function pageHeader(title, subtitle, ...actions) {
  return h("div", { class: "page-head" },
    h("div", null, h("div", { class: "page-title" }, typeof title === "string" ? h("h1", null, title) : title), subtitle ? h("div", { class: "sub" }, subtitle) : null),
    h("div", { class: "row" }, actions));
}

export function breadcrumb(...items) {
  return h("div", { class: "crumbs" }, items.filter(Boolean).map((it, i) => [i ? h("span", { class: "sep" }, "/") : null, typeof it === "string" ? h("span", null, it) : it]));
}

const appCls = { healthy: "ok", updating: "info", degraded: "warn", stopped: "muted" };
export function appStatusPill(d, kind = "Deployment") {
  const s = kind === "DaemonSet" ? dsStatus(d) : appStatus(d);
  return pill(t("status.app." + s), appCls[s]);
}

export function podStatusPill(p) {
  const s = podStatus(p);
  const cls = s === "Running" ? (p.status.ready ? "ok" : "warn")
    : ["CrashLoopBackOff", "Failed", "Unschedulable", "StartError"].includes(s) ? "bad"
    : s === "Succeeded" ? "muted" : s === "Preparing" ? "info" : "warn";
  const label = s === "Running" && !p.status.ready ? t("status.pod.Starting") : t("status.pod." + s, {}, s);
  return pill(label, cls, p.status.message || undefined);
}

export function nodeStatusPill(n) {
  if (n.status.state !== "Ready") return pill(t("status.node.NotReady"), "bad");
  if (n.spec.unschedulable) return pill(t("status.node.Cordoned"), "warn");
  return pill(t("status.node.Ready"), "ok");
}

export function jobStatusPill(j) {
  const phase = j.status.phase || "Pending";
  const cls = { Complete: "ok", Failed: "bad", Running: "info", Pending: "muted" }[phase];
  return pill(t("status.job." + phase, {}, phase), cls);
}

export function readyDots(ready, want) {
  return h("span", { class: "progress" }, Array.from({ length: Math.min(want, 12) }, (_, i) => h("span", { class: i < ready ? "on" : "" })));
}

/**
 * Tabs: tabs(items, active, onSelect) with items [[key, label, renderFn, iconName?]].
 * Clicking a tab calls onSelect(key); the page then re-renders with the new
 * active key. Only the active tab is rendered.
 */
export function tabs(items, active, onSelect) {
  const current = items.find((i) => i[0] === active) || items[0];
  return h("div", null,
    h("div", { class: "tabs" }, items.map(([key, label, , ico]) =>
      h("button", { class: `tab ${key === current[0] ? "active" : ""}`, "data-tab": key, onclick: () => onSelect(key) }, ico ? icon(ico, 14) : null, label))),
    // data-key: switching tabs replaces (and fades in) the content; updates within a tab are patched
    h("div", { class: "tab-body" }, h("div", { class: "page", "data-key": current[0] }, current[2]())));
}
export function eventsTable(events, { showObject = true, compact = false, limit = 200 } = {}) {
  if (!events.length) return h("div", { class: "empty small" }, t("events.none"));
  const list = events.slice(-limit).reverse();
  if (compact) {
    return h("div", { class: "event-list" }, list.map((e) => h("div", { class: `event-item ${e.type === "Warning" ? "warn" : ""}` },
      icon(e.type === "Warning" ? "alert" : "dot", 14),
      h("div", { class: "row" }, h("b", null, e.reason), e.count > 1 ? h("span", { class: "faint small" }, `×${e.count}`) : null, showObject ? h("span", { class: "small" }, objectLink(e.involvedObject.kind, e.involvedObject.name)) : null),
      h("span", { class: "faint small nowrap", title: dateTime(e.lastTimestamp) }, age(e.lastTimestamp)),
      h("div", { class: "ev-msg wrap" }, e.message))));
  }
  return h("div", { class: "table-wrap" }, h("table", null,
    h("thead", null, h("tr", null, h("th", null, t("events.when")), h("th", null, t("events.type")), h("th", null, t("events.reason")),
      showObject ? h("th", null, t("events.object")) : null, h("th", null, t("events.message")))),
    h("tbody", null, list.map((e) => h("tr", null,
      h("td", { class: "nowrap muted", title: dateTime(e.lastTimestamp) }, age(e.lastTimestamp)),
      h("td", null, e.type === "Warning" ? pill(t("events.warning"), "warn") : pill(t("events.normal"), "muted")),
      h("td", { class: "nowrap" }, h("b", null, e.reason), e.count > 1 ? h("span", { class: "faint" }, ` ×${e.count}`) : null),
      showObject ? h("td", { class: "nowrap" }, objectLink(e.involvedObject.kind, e.involvedObject.name)) : null,
      h("td", { class: "wrap message" }, e.message))))));
}

export function objectLink(kind, name) {
  const routes = { Deployment: "apps", Pod: "pods", Service: "services", Node: "nodes", DaemonSet: "daemonsets", Job: "jobs", CronJob: "cronjobs" };
  const r = routes[kind];
  const label = `${t("kind." + kind, {}, kind)} ${name}`;
  return r ? h("a", { href: `#/${r}/${enc(name)}` }, label) : h("span", null, label);
}

export function podOwnerLink(p) {
  const o = podOwner(p);
  return o ? h("a", { href: ownerHref(o) }, o.name) : h("span", { class: "faint" }, "—");
}

export function usageText(u) {
  if (!u) return h("span", { class: "faint" }, "—");
  return h("span", { class: "usage" }, `${fmtCPU(parseCPU(u.cpu))} CPU · ${fmtMem(parseMem(u.memory))}`);
}

/**
 * metricsCard(title, url): a card with live CPU and memory charts fed from
 * /api/v1/metrics/{resource}/{name}. Returns {el, stop}.
 */
export function metricsCard(title, url, { cpuMax, memMax } = {}) {
  const body = h("div", { class: "grid-2" });
  const card = h("div", { class: "card" },
    h("div", { class: "card-head" }, h("h3", null, icon("activity", 15), title), h("span", { class: "faint small" }, t("metrics.last30"))),
    body);
  let timer = null;
  let alive = true;
  const load = async () => {
    try {
      const points = await get(url);
      if (!alive) return;
      const cpu = points.map((p) => [p.t, parseCPU(p.cpu)]);
      const mem = points.map((p) => [p.t, parseMem(p.memory)]);
      patch(body,
        h("div", null, h("div", { class: "chart-legend" }, h("span", { style: { "--c": "var(--accent)" } }, "CPU")),
          areaChart({ series: [{ label: "CPU", color: "#3b82f6", points: cpu }], format: (v) => fmtCPU(Math.round(v)) + " CPU", max: cpuMax, empty: t("metrics.waiting") })),
        h("div", null, h("div", { class: "chart-legend" }, h("span", { style: { "--c": "var(--violet)" } }, t("metrics.memory"))),
          areaChart({ series: [{ label: t("metrics.memory"), color: "#a78bfa", points: mem }], format: (v) => fmtMem(v), max: memMax, empty: t("metrics.waiting") })));
    } catch (e) {
      mount(body, h("div", { class: "faint" }, e.message));
    }
  };
  card._keep = true; // the same element is reused across page re-renders
  load();
  timer = setInterval(load, 5000);
  return { el: card, stop: () => { alive = false; clearInterval(timer); } };
}

/** A live log viewer that streams a pod's output. Call stop() when done. */
export function logViewer(podName) {
  const pre = h("pre", { class: "logs" });
  const status = h("span", { class: "faint small" });
  let follow = true;
  let controller = null;
  let buffer = "";

  const render = () => {
    const atBottom = pre.scrollTop + pre.clientHeight >= pre.scrollHeight - 30;
    pre.textContent = buffer || t("logs.empty");
    if (follow && atBottom) pre.scrollTop = pre.scrollHeight;
  };
  async function connect() {
    controller?.abort();
    controller = new AbortController();
    buffer = "";
    render();
    status.textContent = t("logs.connecting");
    try {
      const res = await fetch(`/api/v1/pods/${enc(podName)}/log?follow=true&tail=1000`, { signal: controller.signal });
      if (!res.ok) {
        const body = await res.json().catch(() => ({}));
        status.textContent = "";
        buffer = body.message || res.statusText;
        render();
        return;
      }
      status.textContent = "● " + t("logs.streaming");
      const reader = res.body.getReader();
      const dec = new TextDecoder();
      for (;;) {
        const { done, value } = await reader.read();
        if (done) break;
        buffer += dec.decode(value, { stream: true });
        if (buffer.length > 2_000_000) buffer = buffer.slice(-1_000_000);
        render();
      }
      status.textContent = t("logs.ended");
    } catch (e) {
      if (e.name !== "AbortError") status.textContent = e.message;
    }
  }
  const followBox = h("label", { class: "check small" }, h("input", { type: "checkbox", checked: true, onchange: (e) => { follow = e.target.checked; } }), t("logs.follow"));
  const wrapBox = h("label", { class: "check small" }, h("input", { type: "checkbox", checked: true, onchange: (e) => pre.classList.toggle("nowrap", !e.target.checked) }), t("logs.wrap"));
  const download = button(t("logs.download"), () => {
    const a = h("a", { href: URL.createObjectURL(new Blob([buffer], { type: "text/plain" })), download: `${podName}.log` });
    a.click();
    URL.revokeObjectURL(a.href);
  }, "small");
  const el = h("div", { class: "log-viewer" },
    h("div", { class: "row log-tools" }, status, h("div", { class: "spacer" }), followBox, wrapBox, button(t("logs.reload"), connect, "small"), download),
    pre);
  el._keep = true;
  connect();
  return { el, stop: () => controller?.abort() };
}

export function openLogs(podName) {
  const viewer = logViewer(podName);
  modal({ title: t("logs.title", { name: podName }), body: viewer.el, wide: true, onClose: viewer.stop });
}

export function errorBox(err) {
  if (!err) return null;
  const problems = String(err.message || err).replace(/^invalid object: /, "").split("; ");
  return h("div", { class: "alert bad" }, problems.length > 1 ? h("ul", null, problems.map((p) => h("li", null, p))) : problems[0]);
}

export function notify(msg) {
  toast(msg);
}

/** Human description of common cron schedules. */
export function describeSchedule(s) {
  s = (s || "").trim();
  const shortcuts = { "@hourly": "cron.hourly", "@daily": "cron.daily", "@midnight": "cron.daily", "@weekly": "cron.weekly", "@monthly": "cron.monthly", "@yearly": "cron.yearly", "@annually": "cron.yearly" };
  if (shortcuts[s]) return t(shortcuts[s]);
  let m = s.match(/^@every\s+(\S+)$/);
  if (m) return t("cron.every", { d: m[1] });
  const f = s.split(/\s+/);
  if (f.length !== 5) return s;
  const [min, hour, dom, mon, dow] = f;
  const pad = (n) => String(n).padStart(2, "0");
  if (min === "*" && hour === "*" && dom === "*" && mon === "*" && dow === "*") return t("cron.everyMinute");
  if ((m = min.match(/^\*\/(\d+)$/)) && hour === "*" && dom === "*" && mon === "*" && dow === "*") return t("cron.everyNMinutes", { n: m[1] });
  if (/^\d+$/.test(min) && hour === "*" && dom === "*" && mon === "*" && dow === "*") return t("cron.hourlyAt", { m: pad(min) });
  if ((m = hour.match(/^\*\/(\d+)$/)) && /^\d+$/.test(min) && dom === "*" && mon === "*" && dow === "*") return t("cron.everyNHours", { n: m[1] });
  if (/^\d+$/.test(min) && /^\d+$/.test(hour) && dom === "*" && mon === "*") {
    const time = `${pad(hour)}:${pad(min)}`;
    if (dow === "*") return t("cron.dailyAt", { time });
    if (dow === "1-5") return t("cron.weekdaysAt", { time });
    if (/^\d$/.test(dow)) return t("cron.weeklyAt", { day: t("cron.day" + dow), time });
  }
  if (/^\d+$/.test(min) && /^\d+$/.test(hour) && /^\d+$/.test(dom) && mon === "*" && dow === "*") return t("cron.monthlyAt", { day: dom, time: `${pad(hour)}:${pad(min)}` });
  return s;
}

// ------------------------------------------------------------ audit log

const RESOURCE_KIND = {
  deployments: "Deployment", pods: "Pod", services: "Service", nodes: "Node", daemonsets: "DaemonSet", jobs: "Job", cronjobs: "CronJob",
};

/** What an audit entry did, in words: "Scaling", "Failed sign-in", ... */
export function auditAction(e) {
  if (e.action === "login" && !e.allowed) return t("audit.action.loginBlocked");
  if (e.action === "login" && e.code >= 400) return t("audit.action.loginFailed");
  return t(`audit.action.${e.action}`, {}, e.action);
}

/** The object of an audit entry, linked when it has a page. */
export function auditObject(e) {
  const kind = RESOURCE_KIND[e.resource];
  const what = t(`audit.res.${e.resource}`, {}, e.resource);
  if (!e.name) return h("span", null, what);
  const label = [h("span", { class: "faint" }, what + " "), h("b", null, e.name)];
  return kind && e.action !== "delete" ? h("a", { href: `#/${kind === "Deployment" ? "apps" : e.resource}/${enc(e.name)}` }, label) : h("span", null, label);
}

function auditWho(e) {
  const ico = e.userKind === "ServiceAccount" ? icon("terminal", 13) : e.userKind === "System" ? icon("server", 13) : null;
  const name = e.userKind === "System" ? t("audit.system") : e.user;
  const pic = ico ? h("span", { class: "avatar small sys" }, ico) : avatar(e.user || "?");
  pic.classList.add("small");
  return h("div", { class: "name-cell" }, pic, h("span", null, name));
}

/** auditTable shows who changed what, newest first. */
export function auditTable(entries) {
  if (!entries.length) return h("div", { class: "empty small" }, t("audit.none"));
  return h("div", { class: "table-wrap" }, h("table", null,
    h("thead", null, h("tr", null, ["events.when", "audit.who", "audit.what", "events.object", "audit.detail", ""].map((k) => h("th", null, k ? t(k) : "")))),
    h("tbody", null, entries.map((e) => h("tr", { "data-key": e.time + e.user + e.action },
      h("td", { class: "nowrap muted", title: dateTime(e.time) }, age(e.time)),
      h("td", { class: "nowrap" }, auditWho(e)),
      h("td", { class: "nowrap" }, auditAction(e)),
      h("td", { class: "nowrap" }, auditObject(e), e.project ? h("span", { class: "tag", style: { marginLeft: "6px" } }, e.project) : null),
      h("td", { class: "wrap message mono small" }, e.detail || ""),
      h("td", { class: "right" }, !e.allowed ? pill(t("audit.forbidden"), "bad") : e.code >= 400 ? pill(t("audit.failed"), "warn") : null))))));
}

/**
 * activityList merges system events and people's actions into one
 * timeline (newest first), for an object's page.
 */
export function activityList(events, entries, limit = 150) {
  const items = [
    ...events.map((e) => ({ at: e.lastTimestamp, event: e })),
    ...entries.map((e) => ({ at: e.time, audit: e })),
  ].sort((a, b) => new Date(b.at) - new Date(a.at)).slice(0, limit);
  if (!items.length) return h("div", { class: "empty small" }, t("events.none"));
  return h("div", { class: "event-list" }, items.map(({ event: e, audit: a }) => a
    ? h("div", { class: `event-item person ${a.allowed ? "" : "warn"}` },
      icon("user", 14),
      h("div", { class: "row" }, h("b", null, a.userKind === "System" ? t("audit.system") : a.user), h("span", null, auditAction(a).toLowerCase()),
        !a.allowed ? pill(t("audit.forbidden"), "bad") : null),
      h("span", { class: "faint small nowrap", title: dateTime(a.time) }, age(a.time)),
      a.detail ? h("div", { class: "ev-msg wrap mono" }, a.detail) : null)
    : h("div", { class: `event-item ${e.type === "Warning" ? "warn" : ""}` },
      icon(e.type === "Warning" ? "alert" : "dot", 14),
      h("div", { class: "row" }, h("b", null, e.reason), e.count > 1 ? h("span", { class: "faint small" }, `×${e.count}`) : null, h("span", { class: "small" }, objectLink(e.involvedObject.kind, e.involvedObject.name))),
      h("span", { class: "faint small nowrap", title: dateTime(e.lastTimestamp) }, age(e.lastTimestamp)),
      h("div", { class: "ev-msg wrap" }, e.message))));
}

/** totalsBar: "21 instances · 0.3 CPU · 82 MB in total" above a list. */
export function totalsBar(countText, u) {
  return h("div", { class: "totals" }, icon("activity", 14), h("b", null, countText),
    u ? [h("span", { class: "faint" }, "·"), h("span", null, t("totals.using")), h("span", { class: "usage" }, `${fmtCPU(parseCPU(u.cpu))} CPU · ${fmtMem(parseMem(u.memory))}`)] : null);
}
