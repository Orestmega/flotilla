// Components shared by several pages.
import { h, mount, pill, age, button, busy, toast, modal, confirmDialog, dateTime, parseCPU, parseMem, fmtCPU, fmtMem, avatar, emptyState } from "../dom.js";
import { icon, shipLoader } from "../icons.js";
import { liveChart } from "../charts.js";
import { t, goDuration } from "../i18n.js";
import { auditDetail, eventMessage, eventTitle, fold, translateServerText } from "../i18n-events.js";
import { state, appStatus, dsStatus, podStatus, podOwner, ownerHref, serviceURL } from "../state.js";
import { get, del, enc } from "../api.js";

export function pageHeader(title, subtitle, ...actions) {
  return h("div", { class: "page-head" },
    h("div", null, h("div", { class: "page-title" }, typeof title === "string" ? h("h1", null, title) : title), subtitle ? h("div", { class: "sub" }, subtitle) : null),
    h("div", { class: "row" }, actions));
}

/**
 * What a page shows when its object is not there. Right after creating
 * something it may still be on its way here, so wait a moment before saying
 * so. opened is performance.now() from when the page was opened, list is the
 * page to go back to.
 */
export function notThere(ico, text, opened, redraw, list) {
  const wait = 1500 - (performance.now() - opened);
  if (wait <= 0) return gone(ico, text, list);
  setTimeout(redraw, wait + 20);
  return h("div", { class: "page-loader" }, shipLoader());
}

/** An object that does not exist (any more), with the way back to its list. */
export function gone(ico, text, list) {
  return emptyState(ico, text, "", h("a", { class: "btn", href: list }, t("ui.toList")));
}

/** The answer to a filter that nothing passes, with a way out. */
export function noMatches(reset) {
  return emptyState("search", t("ui.noMatches"), t("ui.noMatchesHint"), button(t("ui.clearFilters"), reset));
}

/** The end of a long table that shows only its first rows: a button for the rest. */
export function moreRows(left, show) {
  return left > 0 ? h("div", { class: "more-rows" }, button(t("ui.showMore", { n: left }), show)) : null;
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
  return pill(label, cls, translateServerText(p.status.message) || undefined);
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
 * urlTab() is the tab named in the address ("#/apps/web?history"), so that a
 * reload, a shared link or "back" opens the same one. tabs() keeps it there.
 */
export const urlTab = () => (location.hash.split("?")[1] || "").split("&")[0];

function rememberTab(key, first) {
  const page = location.hash.split("?")[0] || "#/";
  history.replaceState(history.state, "", key === first ? page : `${page}?${key}`);
}

/**
 * Tabs: tabs(items, active, onSelect) with items [[key, label, renderFn, iconName?, count?]].
 * Clicking a tab calls onSelect(key); the page then re-renders with the new
 * active key. Only the active tab is rendered.
 */
export function tabs(items, active, onSelect) {
  const current = items.find((i) => i[0] === active) || items[0];
  const go = (key) => { rememberTab(key, items[0][0]); onSelect(key); };
  const onKey = (e) => {
    const step = { ArrowRight: 1, ArrowLeft: -1 }[e.key];
    if (!step) return;
    e.preventDefault();
    const next = items[(items.indexOf(current) + step + items.length) % items.length][0];
    go(next);
    e.currentTarget.querySelector(`[data-tab="${next}"]`)?.focus();
  };
  return h("div", null,
    h("div", { class: "tabs", role: "tablist", onkeydown: onKey }, items.map(([key, label, , ico, count]) =>
      h("button", {
        class: `tab ${key === current[0] ? "active" : ""}`, type: "button", role: "tab", "aria-selected": String(key === current[0]), tabindex: key === current[0] ? "0" : "-1",
        "data-tab": key, onclick: () => go(key),
      }, ico ? icon(ico, 14) : null, label, count ? h("span", { class: "count" }, count) : null))),
    // data-key: switching tabs replaces (and fades in) the content; updates within a tab are patched
    h("div", { class: "tab-body" }, h("div", { class: "page", role: "tabpanel", "data-key": current[0] }, current[2]())));
}

/**
 * serverText("td", "message", "Started process (pid 42)") shows a text of the
 * server in the reader's language. The server's own words, which the CLI
 * prints too, stay available in the tooltip.
 */
export function serverText(tag, cls, raw, shown = translateServerText(raw)) {
  return h(tag, { class: cls, title: shown === raw ? null : raw }, shown);
}

export function eventsTable(events, { showObject = true, compact = false, limit = 200 } = {}) {
  if (!events.length) return h("div", { class: "empty small" }, t("events.none"));
  const list = events.slice(-limit).reverse();
  if (compact) return h("div", { class: "event-list" }, list.map((e) => eventItem(e, showObject)));
  return h("div", { class: "table-wrap" }, h("table", null,
    h("thead", null, h("tr", null, h("th", null, t("events.when")), h("th", null, t("events.type")), h("th", null, t("events.reason")),
      showObject ? h("th", null, t("events.object")) : null, h("th", null, t("events.message")))),
    h("tbody", null, list.map((e) => h("tr", { "data-key": e.metadata?.name },
      h("td", { class: "nowrap muted", title: dateTime(e.lastTimestamp) }, age(e.lastTimestamp)),
      h("td", null, e.type === "Warning" ? pill(t("events.warning"), "warn") : pill(t("events.normal"), "muted")),
      h("td", { class: "nowrap" }, serverText("b", null, e.reason, eventTitle(e)), e.count > 1 ? h("span", { class: "faint" }, ` ×${e.count}`) : null),
      showObject ? h("td", { class: "nowrap" }, objectLink(e.involvedObject.kind, e.involvedObject.name)) : null,
      serverText("td", "wrap message", e.message, eventMessage(e)))))));
}

// One event of a compact list.
function eventItem(e, showObject = true) {
  const warning = e.type === "Warning";
  return h("div", { class: `event-item ${warning ? "warn" : ""}`, "data-key": e.metadata?.name },
    icon(warning ? "alert" : "dot", 14),
    h("div", { class: "row" }, serverText("b", null, e.reason, eventTitle(e)), e.count > 1 ? h("span", { class: "faint small" }, `×${e.count}`) : null, showObject ? h("span", { class: "small" }, objectLink(e.involvedObject.kind, e.involvedObject.name)) : null),
    h("span", { class: "faint small nowrap", title: dateTime(e.lastTimestamp) }, age(e.lastTimestamp)),
    serverText("div", "ev-msg wrap", e.message, eventMessage(e)));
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
  return h("span", { class: "usage" }, usageWords(u));
}

const usageWords = (u) => `${fmtCPU(parseCPU(u.cpu))} CPU · ${fmtMem(parseMem(u.memory))}`;

const GB = 2 ** 30, MB = 2 ** 20;

/** The two charts used everywhere; their scales start at 0.1 CPU and 10 MB, so that noise looks like noise. */
export function cpuChart(opts) {
  return liveChart({
    tone: "cpu", label: "CPU", units: [1000], floor: 100, format: (v) => `${fmtCPU(Math.round(v))} CPU`, axis: (v) => fmtCPU(Math.round(v)),
    words: { waiting: t("metrics.waiting"), peak: t("ui.peak") }, ...opts,
  });
}
export function memChart(opts) {
  return liveChart({
    tone: "mem", label: t("metrics.memory"), units: [GB, MB], floor: 10 * MB, format: fmtMem,
    words: { waiting: t("metrics.waiting"), peak: t("ui.peak") }, ...opts,
  });
}

/** The server's clock, as of the last measurement (unix seconds). */
export const metricsNow = () => state.metrics.cluster?.at(-1)?.t || 0;

/**
 * metricsCard(title, url): a card with live CPU and memory charts fed from
 * /api/v1/metrics/{resource}/{name}. limits() returns {cpu, mem}, the most
 * there can be. Returns {el, stop}.
 */
export function metricsCard(title, url, limits = () => ({})) {
  const cpu = cpuChart(), mem = memChart();
  const card = h("div", { class: "card" },
    h("div", { class: "card-head" }, h("h3", null, icon("activity", 15), title), h("span", { class: "faint small" }, t("metrics.last30"))),
    h("div", { class: "grid-2 charts" }, h("div", null, cpu.head, cpu.el), h("div", null, mem.head, mem.el)));
  card._keep = true; // the same element is reused across page re-renders
  let loaded = false;
  const load = async () => {
    if (loaded && (document.hidden || !card.isConnected)) return; // nobody is looking
    try {
      const points = await get(url);
      const now = metricsNow(), cap = limits();
      loaded = true;
      cpu.update(points.map((p) => [p.t, parseCPU(p.cpu)]), { now, cap: cap.cpu });
      mem.update(points.map((p) => [p.t, parseMem(p.memory)]), { now, cap: cap.mem });
    } catch (e) {
      if (!loaded) for (const c of [cpu, mem]) c.explain(e.message);
    }
  };
  load();
  const timer = setInterval(load, 5000);
  return { el: card, stop: () => clearInterval(timer) };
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
        // 404: the program has not started yet, so there is nothing to show
        buffer = body.message ? translateServerText(body.message) : res.status === 404 ? "" : t("common.serverError", { code: res.status });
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
      if (e.name !== "AbortError") status.textContent = t("logs.lost");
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

/** field("Name", input, hint): one labelled control of a form. */
export const field = (label, input, hint) => h("label", { class: "field" }, h("span", { class: "field-label" }, label), input, hint ? h("span", { class: "hint" }, hint) : null);

/** The same for a group of controls; inside a <label> a click next to them would press the first one. */
export const fieldGroup = (label, controls, hint) => h("div", { class: "field", role: "group", "aria-label": label }, h("span", { class: "field-label" }, label), controls, hint ? h("span", { class: "hint" }, hint) : null);

/** segmented([["dark", "Dark", "moon"], ...], () => value, (v) => ...): a choice of a few options. */
export function segmented(options, value, choose) {
  const show = (btn) => { // on the buttons that are on screen, which may be older than these ones (see patch)
    const on = btn.dataset.value === value();
    btn.classList.toggle("active", on);
    btn.setAttribute("aria-pressed", String(on));
  };
  const el = h("div", { class: "segmented" }, options.map(([v, label, ico]) => h("button", {
    type: "button", "data-value": v,
    onclick: (e) => {
      const all = [...e.currentTarget.parentElement.children];
      choose(v, e);
      all.forEach(show);
    },
  }, ico ? icon(ico, 14) : null, label)));
  [...el.children].forEach(show);
  return el;
}

/** Run a form's action with a spinner on its button; what goes wrong is shown in the errors element. */
export function submitForm(btn, errors, action) {
  mount(errors);
  return busy(btn, async () => {
    try {
      await action();
    } catch (e) {
      mount(errors, errorBox(e));
      errors.scrollIntoView({ behavior: "smooth", block: "nearest" });
    }
  });
}

/** Grey bars in place of a table that is being loaded. */
export function tableSkeleton(rows = 4) {
  return h("div", { class: "table-wrap", "aria-busy": "true" }, Array.from({ length: rows }, (_, i) =>
    h("div", { class: "skeleton-row" }, [24, 16, 12].map((w, j) => h("span", { class: "skeleton", style: { width: `${w - ((i * 5 + j * 3) % 8)}%` } })))));
}

/**
 * Ask, then delete the object at path; resolves to whether it is gone. said is
 * the toast afterwards; to is the page to go to, which takes the place of the
 * deleted object's page in the history, so that "back" does not lead to it.
 */
export async function askAndDelete({ title, message, path, said, to }) {
  if (!await confirmDialog({ title, message, confirmLabel: t("common.delete"), danger: true })) return false;
  try {
    await del(path);
    if (said) toast(said);
    if (to) location.replace(to);
    return true;
  } catch (e) {
    toast(e.message, "bad");
    return false;
  }
}

/** Where a service can be opened, as a link in a new tab. */
export const addressLink = (port) => h("a", { href: serviceURL(port), target: "_blank", rel: "noopener", class: "ext" }, `${location.hostname}:${port}`, icon("external", 12));

const WEEKDAYS = ["sun", "mon", "tue", "wed", "thu", "fri", "sat"];

/** "1,3" or "mon-wed" → numbers of the days, Monday first; undefined when it is something else. */
function cronWeekdays(text) {
  const days = new Set();
  for (const part of text.toLowerCase().split(",")) {
    const [, from, to = from] = /^([0-6]|[a-z]{3})(?:-([0-6]|[a-z]{3}))?$/.exec(part) || [];
    const [first, last] = [from, to].map((d) => (/^\d$/.test(d) ? Number(d) : WEEKDAYS.indexOf(d)));
    if (first < 0 || last < first) return undefined;
    for (let d = first; d <= last; d++) days.add(d);
  }
  return [...days].sort((a, b) => ((a + 6) % 7) - ((b + 6) % 7));
}

const inWords = (list) => (list.length > 1 ? list.slice(0, -1).join(", ") + t("cron.and") : "") + list.slice(-1);

/** Human description of common cron schedules; any other one is shown as it is. */
export function describeSchedule(s) {
  s = (s || "").trim();
  const shortcuts = {
    "@hourly": "cron.hourly", "@daily": "cron.daily", "@midnight": "cron.daily", "@weekly": "cron.weekly", "@monthly": "cron.monthly",
    "@yearly": "cron.yearly", "@annually": "cron.yearly", "@every 1m": "cron.everyMinute", "@every 1h": "cron.hourly",
  };
  if (Object.hasOwn(shortcuts, s)) return t(shortcuts[s]);
  const every = s.match(/^@every\s+(\S+)$/);
  if (every) return t("cron.every", { d: goDuration(every[1]) });

  const fields = s.split(/\s+/);
  if (fields.length !== 5) return s;
  const [min, hour, dom, mon, dow] = fields;
  const step = (v) => Number(/^\*\/(\d+)$/.exec(v)?.[1] || 0); // "*/5" → 5
  const number = (v, from, to) => /^\d+$/.test(v) && Number(v) >= from && Number(v) <= to;
  const anyDay = dom === "*" && mon === "*" && dow === "*";
  if (anyDay && hour === "*") {
    if (min === "*" || step(min) === 1) return t("cron.everyMinute");
    if (step(min)) return t("cron.everyNMinutes", { n: step(min) });
    if (number(min, 0, 59)) return Number(min) ? t("cron.hourlyAt", { n: Number(min) }) : t("cron.hourly");
  }
  if (!number(min, 0, 59) || mon !== "*") return s;
  if (anyDay && step(hour)) return step(hour) === 1 ? t("cron.hourly") : t("cron.everyNHours", { n: step(hour) });
  const hours = [...new Set(hour.split(","))];
  if (hours.length > 4 || !hours.every((v) => number(v, 0, 23))) return s;
  const time = inWords(hours.sort((a, b) => a - b).map((v) => `${v.padStart(2, "0")}:${min.padStart(2, "0")}`));
  if (anyDay) return t("cron.dailyAt", { time });
  if (dow === "*") return number(dom, 1, 31) ? t("cron.monthlyAt", { day: Number(dom), time }) : s;
  const days = dom === "*" && cronWeekdays(dow);
  if (!days) return s;
  if (days.length === 7) return t("cron.dailyAt", { time });
  if (String(days) === "1,2,3,4,5") return t("cron.weekdaysAt", { time });
  return t("cron.weeklyAt", { day: inWords(days.map((d) => t("cron.day" + d))), time });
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

// Whoever holds the cluster token has no name, and neither has a sign-in to an account that does not exist.
const auditActor = (e) => (e.userKind === "System" ? t("audit.system") : !e.userKind && e.user === "unknown" ? t("audit.unknown") : e.user);

/** Everything about an audit entry a person may search for: what is shown and what the server wrote. */
export function auditSearchText(e) {
  const result = !e.allowed ? t("audit.forbidden") : e.code >= 400 ? t("audit.failed") : "";
  return fold([
    auditActor(e), auditAction(e), t(`audit.res.${e.resource}`, {}, ""), e.name, e.project, auditDetail(e.detail, e.resource), result,
    e.user, e.action, e.resource, e.detail,
  ].join(" "));
}

// One manifest can change several objects in the same moment.
const auditKey = (e) => [e.time, e.user, e.action, e.resource, e.name].join(" ");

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
  const pic = ico ? h("span", { class: "avatar small sys" }, ico) : avatar((e.userKind && e.user) || "?");
  pic.classList.add("small");
  return h("div", { class: "name-cell" }, pic, h("span", null, auditActor(e)));
}

/** auditTable shows who changed what, newest first. */
export function auditTable(entries) {
  if (!entries.length) return h("div", { class: "empty small" }, t("audit.none"));
  return h("div", { class: "table-wrap" }, h("table", null,
    h("thead", null, h("tr", null, ["events.when", "audit.who", "audit.what", "events.object", "audit.detail", ""].map((k) => h("th", null, k ? t(k) : "")))),
    h("tbody", null, entries.map((e) => h("tr", { "data-key": auditKey(e) },
      h("td", { class: "nowrap muted", title: dateTime(e.time) }, age(e.time)),
      h("td", { class: "nowrap" }, auditWho(e)),
      h("td", { class: "nowrap" }, auditAction(e)),
      h("td", { class: "nowrap" }, auditObject(e), e.project ? h("span", { class: "tag", style: { marginLeft: "6px" } }, e.project) : null),
      serverText("td", "wrap message mono small", e.detail || "", auditDetail(e.detail, e.resource)),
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
    ? h("div", { class: `event-item person ${a.allowed ? "" : "warn"}`, "data-key": auditKey(a) },
      icon("user", 14),
      h("div", { class: "row" }, h("b", null, t("audit.by", { who: auditActor(a) })), h("span", null, auditAction(a).toLowerCase()),
        !a.allowed ? pill(t("audit.forbidden"), "bad") : null),
      h("span", { class: "faint small nowrap", title: dateTime(a.time) }, age(a.time)),
      a.detail ? serverText("div", "ev-msg wrap mono", a.detail, auditDetail(a.detail, a.resource)) : null)
    : eventItem(e)));
}

/** totals("21 instances", usage): what a list adds up to, for the end of its toolbar. */
export function totals(countText, u) {
  return [h("b", null, countText), u ? [h("span", { class: "faint" }, "·"), h("span", null, `${t("totals.using")} ${usageWords(u)}`)] : null];
}
