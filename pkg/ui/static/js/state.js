// Live cluster state. The lists are read once; after that every change comes
// through the watch stream and is applied to the list it belongs to, so an
// open dashboard costs next to nothing. Usage and events are not part of the
// stream and are read every few seconds.
import { get } from "./api.js";
import { t } from "./i18n.js";
import { LISTS, SEALED, applyEvent, isHeartbeat, backoff } from "./live.js";

const RESOURCES = ["nodes", "pods", "deployments", "daemonsets", "replicasets", "services", "jobs", "cronjobs",
  "autoscalers", "configmaps", "secrets", "ingresses", "notificationchannels", "projects"];
// Lists filtered by the selected project.
const PROJECT_SCOPED = ["pods", "deployments", "daemonsets", "replicasets", "services", "jobs", "cronjobs", "autoscalers", "configmaps", "secrets", "ingresses"];
export const PROJECT_LABEL = "flotilla.io/project";
/** The project an object belongs to ("" = none). */
export const projOf = (o) => o?.metadata?.labels?.[PROJECT_LABEL] || "";

export const state = {
  loaded: false,
  connected: false,
  offlineSince: 0, // when the connection was lost (ms)
  events: [],
  audit: [], // who changed what, kept up to date while a page asks for it (see watchAudit)
  auditLoaded: false,
  info: {},
  metrics: { pods: {}, nodes: {}, cluster: [] },
  project: localStorage.getItem("flotilla.project") || "",
  all: {},
  me: null, // {kind, name, superuser, grants: [{role, project, binding, rules}]}
};
for (const r of RESOURCES) state[r] = [];

const listeners = new Set();
export function subscribe(fn) {
  listeners.add(fn);
  return () => listeners.delete(fn);
}
function notify() {
  clearTimeout(notifyTimer);
  notifyTimer = null;
  for (const fn of listeners) {
    try { fn(); } catch (e) { console.error(e); }
  }
}

// Changes come in bursts (starting an app touches a dozen objects), so pages
// are redrawn at most every NOTIFY_MS.
const NOTIFY_MS = 100;
let notifyTimer = null;
function notifySoon() {
  notifyTimer ??= setTimeout(notify, NOTIFY_MS);
}

function applyProject() {
  for (const r of RESOURCES) {
    const list = state.all[r] || [];
    state[r] = state.project && PROJECT_SCOPED.includes(r)
      ? list.filter((o) => (o.metadata.labels || {})[PROJECT_LABEL] === state.project)
      : list;
  }
}

export function setProject(name) {
  state.project = name;
  localStorage.setItem("flotilla.project", name);
  applyProject();
  notify();
}

/** Labels to put on new objects (the current project). */
export function projectLabels() {
  return state.project ? { [PROJECT_LABEL]: state.project } : {};
}

// ------------------------------------------------------------ access (mirrors pkg/rbac)

const PROJECT_RESOURCES = ["pods", "pods/log", "replicasets", "deployments", "services", "jobs", "cronjobs", "daemonsets",
  "autoscalers", "configmaps", "secrets", "ingresses"];
const ruleAllows = (r, verb, resource) =>
  (r.verbs.includes("*") || r.verbs.includes(verb)) && (r.resources.includes("*") || r.resources.includes(resource));

export async function loadMe() {
  state.me = await get("/api/auth/whoami").catch(() => null);
  // People who only work inside projects start in their first project.
  const projects = grantProjects();
  if (state.me && !state.me.superuser && !hasClusterGrant() && projects.length && !projects.includes(state.project)) {
    state.project = projects[0];
    localStorage.setItem("flotilla.project", state.project);
  }
}

const hasClusterGrant = () => (state.me?.grants || []).some((g) => !g.project);
/** Projects the user has a role in (besides cluster-wide roles). */
export const grantProjects = () => [...new Set((state.me?.grants || []).map((g) => g.project).filter(Boolean))];

/**
 * can("update", "deployments", "shop"): may the signed-in user do this to an
 * object of that project? project undefined = the project selected in the top bar.
 */
export function can(verb, resource, project) {
  const me = state.me;
  if (!me || me.superuser) return true; // the server decides anyway
  const p = project === undefined ? state.project : project || "";
  return me.grants.some((g) => {
    if (g.project && (!PROJECT_RESOURCES.includes(resource) || g.project !== p)) return false;
    return g.rules.some((r) => ruleAllows(r, verb, resource));
  });
}

/** canSomewhere("list", "nodes"): allowed in at least one project or cluster-wide. */
export function canSomewhere(verb, resource) {
  const me = state.me;
  if (!me || me.superuser) return true;
  return me.grants.some((g) => (!g.project || PROJECT_RESOURCES.includes(resource)) && g.rules.some((r) => ruleAllows(r, verb, resource)));
}

/** A short description of the user's access, e.g. "cluster-admin" or "edit · shop". */
export function roleSummary() {
  const me = state.me;
  if (!me) return "";
  if (me.superuser) return me.insecure ? t("access.noLogin") : t("access.kind.System");
  if (!me.grants.length) return "—";
  return me.grants.map((g) => t("role." + g.role, {}, g.role) + (g.project ? ` · ${g.project}` : "")).join(", ");
}

// ------------------------------------------------------------ reading lists

const TICK_MS = 5000; // how often agents report usage
const RESYNC_MS = 120_000; // a safety net: read everything again now and then

/** Read one list. A server that is away keeps the last known content on screen. */
async function readList(r) {
  try {
    return (await get(`/api/v1/${r}`)).items || [];
  } catch (e) {
    return e.status === 403 ? [] : state.all[r] || [];
  }
}

let session = 0; // grows on every stop(), so that answers for a signed-out user are dropped
let queue = null; // watch events that arrive while the lists are being read
let running = null;
let next = null;

/**
 * refresh() reads every list again. When a read is already under way it may
 * have missed the caller's change, so another one follows it.
 */
export function refresh() {
  if (!running) {
    const run = running = readAll().catch((e) => console.warn("refresh failed", e)).finally(() => { if (running === run) running = null; });
    return run;
  }
  const mine = session;
  next ??= running.then(() => {
    next = null;
    return mine === session ? refresh() : undefined;
  });
  return next;
}

async function readAll() {
  const mine = session;
  queue = [];
  const [lists] = await Promise.all([Promise.all(RESOURCES.map(readList)), readLive()]);
  if (mine !== session) return;
  RESOURCES.forEach((r, i) => { state.all[r] = lists[i]; });
  const missed = queue;
  queue = null;
  missed.forEach(apply);
  if (state.project && !state.all.projects.some((p) => p.metadata.name === state.project) && !grantProjects().includes(state.project)) state.project = "";
  applyProject();
  state.loaded = true;
  notify();
}

/** Events, usage and (when a page shows it) the audit log. */
async function readLive() {
  const mine = session;
  const keep = (old) => () => old;
  const [events, metrics, audit] = await Promise.all([
    get("/api/v1/events").then((l) => l.items || []).catch(keep(state.events)),
    get("/api/v1/metrics").catch(keep(state.metrics)),
    auditWatchers > 0 && can("list", "audit", "") ? readAudit() : null,
  ]);
  if (mine !== session) return;
  state.events = events;
  state.metrics = metrics;
  if (audit) state.audit = audit;
}

const readAudit = () => get("/api/v1/audit?limit=500").then((l) => l.items || []).catch(() => state.audit).finally(() => { state.auditLoaded = true; });

let auditWatchers = 0;
/**
 * watchAudit() keeps state.audit up to date until the returned function is
 * called. Pages that show who changed what use it.
 */
export function watchAudit() {
  if (!can("list", "audit", "")) return () => {};
  auditWatchers++;
  readAudit().then((list) => { state.audit = list; notifySoon(); });
  let released = false;
  return () => {
    if (!released) auditWatchers--;
    released = true;
  };
}

// ------------------------------------------------------------ the watch stream

/** Apply one watch event to its list. Reports whether anything visible changed. */
function apply(ev) {
  const r = LISTS[ev.kind];
  if (!r) return false;
  const before = state.all[r] || [];
  const after = applyEvent(before, ev);
  if (after === before) return false;
  state.all[r] = after;
  return !isHeartbeat(before.find((o) => o.metadata.name === ev.name), ev.object);
}

function onEvent(ev) {
  if (SEALED.has(ev.kind)) return rereadSoon(LISTS[ev.kind]);
  queue?.push(ev);
  const visible = apply(ev);
  applyProject();
  if (visible) notifySoon();
}

const rereading = new Map();
function rereadSoon(r) {
  if (rereading.has(r)) return;
  rereading.set(r, setTimeout(async () => {
    rereading.delete(r);
    state.all[r] = await readList(r);
    applyProject();
    notifySoon();
  }, 150));
}

let source = null;
let attempt = 0;
let retryTimer = null;
let reconnected = () => {};
/** onReconnect(fn) runs fn after the connection to the server came back. */
export function onReconnect(fn) { reconnected = fn; }

function setConnected(on) {
  if (state.connected === on && (on || state.offlineSince)) return;
  state.connected = on;
  state.offlineSince = on ? 0 : Date.now();
  notify();
}

/** Open the stream; resolves once it is open (or did not open for a second). */
function connect() {
  clearTimeout(retryTimer);
  source?.close();
  return new Promise((resolve) => {
    setTimeout(resolve, 1000);
    const es = source = new EventSource("/api/v1/watch");
    es.onopen = () => {
      const again = state.loaded || running; // changes made before the stream opened were missed
      attempt = 0;
      setConnected(true);
      resolve();
      if (again) refresh().then(reconnected);
    };
    es.onmessage = (m) => onEvent(JSON.parse(m.data));
    es.onerror = () => {
      // Browsers stop retrying when the server answers with an error, and
      // otherwise wait a fixed time. Doing it here covers both cases.
      es.close();
      if (es !== source) return;
      setConnected(false);
      retryTimer = setTimeout(connect, backoff(attempt++));
    };
  });
}

/** Try to reconnect right away instead of waiting for the next attempt. */
export function reconnectNow() {
  if (state.connected || !source) return;
  attempt = 0;
  connect();
}

let ticker = null;
let resyncTimer = null;
let ticking = false;
async function tick() {
  if (document.hidden || ticking || !state.loaded) return; // nobody is looking
  ticking = true;
  try {
    await readLive();
    notify(); // also moves "3 s ago" and the like forward
  } finally {
    ticking = false;
  }
}

function onVisible() {
  if (document.hidden) return;
  reconnectNow();
  tick();
}

export async function start() {
  state.info = await get("/api/v1/info").catch(() => ({}));
  await connect(); // first, so that no change slips in between the lists and the stream
  await refresh();
  ticker = setInterval(tick, TICK_MS);
  resyncTimer = setInterval(resync, RESYNC_MS);
  document.addEventListener("visibilitychange", onVisible);
  window.addEventListener("online", reconnectNow);
}

/** Read everything again, together with what the user may do now. */
async function resync() {
  if (document.hidden || !state.connected) return;
  await get("/api/auth/whoami").then((me) => { state.me = me; }).catch(() => {});
  refresh();
}

export function stop() {
  session++;
  running = next = queue = null;
  const es = source;
  source = null;
  es?.close();
  clearTimeout(retryTimer);
  clearInterval(ticker);
  clearInterval(resyncTimer);
  document.removeEventListener("visibilitychange", onVisible);
  window.removeEventListener("online", reconnectNow);
  state.loaded = false;
  state.connected = false;
}

// ------------------------------------------------------------ lookups

const find = (list, name) => list.find((o) => o.metadata.name === name);
export const deployment = (name) => find(state.all.deployments || [], name);
export const daemonset = (name) => find(state.all.daemonsets || [], name);
export const service = (name) => find(state.all.services || [], name);
export const node = (name) => find(state.nodes, name);
/** What a computer really has: {cpu, memory}. It may offer apps less than that (status.capacity). */
export const machine = (n) => (n.status.machine?.memory ? n.status.machine : n.status.capacity);
export const pod = (name) => find(state.all.pods || [], name);
export const job = (name) => find(state.all.jobs || [], name);
export const cronjob = (name) => find(state.all.cronjobs || [], name);
export const autoscaler = (target) => (state.all.autoscalers || []).find((a) => a.spec.target === target);

/** The app (deployment or daemon set) a pod belongs to: {kind, name}. */
export function podOwner(p) {
  const refs = p.metadata.ownerReferences || [];
  const rsRef = refs.find((r) => r.kind === "ReplicaSet");
  if (rsRef) {
    const rs = (state.all.replicasets || []).find((r) => r.metadata.uid === rsRef.uid);
    const d = rs && (rs.metadata.ownerReferences || []).find((r) => r.kind === "Deployment");
    return d ? { kind: "Deployment", name: d.name } : null;
  }
  const other = refs.find((r) => r.kind === "DaemonSet" || r.kind === "Job");
  return other ? { kind: other.kind, name: other.name } : null;
}

export function podApp(p) {
  const o = podOwner(p);
  return o && o.kind === "Deployment" ? o.name : null;
}

export function ownerHref(o) {
  if (!o) return null;
  return { Deployment: "#/apps/", DaemonSet: "#/daemonsets/", Job: "#/jobs/" }[o.kind] + encodeURIComponent(o.name);
}

// The instances of every app, "Deployment/web" -> pods. A list is replaced when
// something in it changes, so the index is right for as long as both are the same.
let index = {};
function podsByApp() {
  const { pods = [], replicasets = [] } = state.all;
  if (index.pods !== pods || index.replicasets !== replicasets) {
    const byApp = new Map();
    for (const p of pods) {
      const o = podOwner(p), key = o && `${o.kind}/${o.name}`;
      if (key) byApp.set(key, [...(byApp.get(key) || []), p]);
    }
    index = { pods, replicasets, byApp };
  }
  return index.byApp;
}

export const appPods = (name, kind = "Deployment") => [...(podsByApp().get(`${kind}/${name}`) || [])];

export function appReplicaSets(d) {
  return (state.all.replicasets || [])
    .filter((rs) => (rs.metadata.ownerReferences || []).some((r) => r.uid === d.metadata.uid))
    .sort((a, b) => revision(b) - revision(a));
}

export const revision = (rs) => Number(rs.metadata.annotations?.["flotilla.io/revision"] || 0);

/** Services whose selector matches the workload's pods. */
export function appServices(d) {
  const labels = d.spec.template.metadata.labels || {};
  return (state.all.services || []).filter((s) => {
    const sel = s.spec.selector || {};
    const keys = Object.keys(sel);
    return keys.length > 0 && keys.every((k) => labels[k] === sel[k]);
  });
}

export function servicePods(s) {
  const sel = s.spec.selector || {};
  return (state.all.pods || []).filter((p) => Object.entries(sel).every(([k, v]) => (p.metadata.labels || {})[k] === v));
}

/** The instances of an app that run its newest version. */
export function newestPods(d) {
  const uid = appReplicaSets(d)[0]?.metadata.uid;
  return appPods(d.metadata.name).filter((p) => (p.metadata.ownerReferences || []).some((r) => r.uid === uid));
}

/** healthy | starting | updating | stuck (the new version fails) | degraded | down | stopped */
export function appStatus(d) {
  const want = d.spec.replicas ?? 1;
  const s = d.status;
  if (want === 0 && !s.replicas) return "stopped";
  const behind = (s.observedGeneration || 0) < (d.metadata.generation || 0) || s.updatedReplicas < want || s.replicas > s.updatedReplicas;
  if (behind && s.revision > 1) return newestPods(d).some(podProblem) ? "stuck" : "updating"; // the first version replaces nothing
  return readiness(d, "Deployment", want);
}

export function dsStatus(d) {
  const s = d.status;
  if (!s.desired) return "stopped";
  if (s.updated < s.desired) return "updating";
  return readiness(d, "DaemonSet", s.desired);
}

function readiness(d, kind, want) {
  const ready = readyCount(d, kind);
  if (ready >= want) return "healthy";
  const pods = appPods(d.metadata.name, kind);
  const coming = pods.length ? pods.every((p) => ["Running", "Terminating"].includes(podStatus(p)) || isComing(p)) : within(START_MS, d.metadata.creationTimestamp);
  if (coming) return "starting";
  return ready ? "degraded" : "down";
}

/** How many instances of an app are ready. One that has just crashed does not count yet. */
export function readyCount(d, kind = "Deployment") {
  const ready = (kind === "DaemonSet" ? d.status.ready : d.status.readyReplicas) || 0;
  const pods = appPods(d.metadata.name, kind); // none for somebody who may not see them
  return pods.length ? Math.min(ready, pods.filter((p) => podStatus(p) === "Running").length) : ready;
}

/** What an instance is doing: "Running" is one that works, "Starting" one that is not ready. */
export function podStatus(p) {
  const s = p.status;
  if (p.metadata.deletionTimestamp) return "Terminating";
  if (s.reason && !["Succeeded", "Failed"].includes(s.phase)) return s.reason;
  if (s.phase === "Running" && (!s.ready || onTrial(p))) return "Starting";
  return s.phase || "Pending";
}

const STABLE_MS = 10_000; // an app that has crashed must run this long to count as well again, as in the agent
const START_MS = 60_000; // a new instance that is not ready by then needs attention
/** Is a time less than so long ago? The clocks of two computers may differ. */
const within = (ms, ts) => Math.abs(Date.now() - new Date(ts)) < ms;

/**
 * An instance that has failed and is trying again. Most of them fail again, so
 * it is no good news yet, and the page would jump at every attempt.
 */
function onTrial(p) {
  const { phase, reason, ready, startedAt, lastExitCode: code } = p.status;
  if (code == null) return false;
  if (reason) return reason === "Preparing";
  return phase === "Running" && code >= 0 && within(ready ? STABLE_MS : START_MS, startedAt);
}

/** An instance that is on its way for the first time: nothing is wrong so far. */
function isComing(p) {
  if (p.status.lastExitCode != null) return false;
  const s = podStatus(p);
  return s === "Preparing" || (s === "Starting" && within(START_MS, p.status.startedAt)) || (s === "Pending" && within(START_MS, p.metadata.creationTimestamp));
}

const DAY_MS = 86400_000;
/** A failed job is old news after a day, or once a later run of the same cron job went well. */
function jobProblem(j) {
  if (j.status.phase !== "Failed") return false;
  const done = (x) => new Date(x.status.completionTime || x.metadata.creationTimestamp).getTime();
  if (Date.now() - done(j) > DAY_MS) return false;
  const cron = (j.metadata.ownerReferences || []).find((r) => r.kind === "CronJob");
  return !cron || !(state.all.jobs || []).some((x) => x.status.phase === "Complete" && done(x) > done(j)
    && (x.metadata.ownerReferences || []).some((r) => r.kind === "CronJob" && r.name === cron.name));
}

/**
 * problems() lists what needs attention in the selected project:
 * [{kind, name, reason, detail, app}] where app is the {kind, name} it belongs to.
 */
export function problems() {
  const out = [];
  for (const n of state.nodes) if (n.status.state !== "Ready") out.push({ kind: "Node", name: n.metadata.name, reason: "NotReady", detail: n.status.message });
  for (const p of state.pods) {
    const wrong = podProblem(p);
    if (wrong) out.push({ kind: "Pod", name: p.metadata.name, ...wrong, app: podOwner(p) });
  }
  for (const j of state.jobs) if (jobProblem(j)) out.push({ kind: "Job", name: j.metadata.name, reason: "Failed", detail: j.status.message });
  for (const c of state.notificationchannels) if (!c.spec.disabled && c.status?.lastError) out.push({ kind: "NotificationChannel", name: c.metadata.name, reason: "NotSent", detail: c.status.lastError });
  return out;
}

/** What is wrong with an instance: {reason, detail}, or null. */
export function podProblem(p) {
  const s = podStatus(p), { lastExitCode: code, message } = p.status;
  if (s !== "Terminating" && onTrial(p)) return { reason: code < 0 ? "StartError" : "CrashLoopBackOff", detail: message || `process exited with code ${code}` };
  const wrong = ["CrashLoopBackOff", "Unschedulable", "StartError"].includes(s) ||
    (s === "Failed" && !(p.metadata.ownerReferences || []).some((r) => r.kind === "Job"));
  return wrong ? { reason: s, detail: message } : null;
}

export function serviceURL(port) {
  return `http://${location.hostname}:${port}`;
}

/** The address of a route as it reads: "shop.local:8080/api". Without a host it is the gateway's own. */
export function ingressLabel(host, path) {
  const port = (state.info.ingress || "").split(":").pop();
  return `${host || location.hostname}${port && port !== "80" ? ":" + port : ""}${path || "/"}`;
}

/** The address to open for it; "*.shop.local" has none of its own. */
export const ingressURL = (host, path) => "http://" + ingressLabel(host?.startsWith("*") ? "" : host, path);

// ------------------------------------------------------------ metrics

export function podUsage(name) {
  return state.metrics.pods?.[name] || null;
}

/** Summed usage of a list of pods, in the same form as podUsage: {cpu: "250m", memory: bytes}. */
export function usageOf(pods, parseCPU, parseMem) {
  let cpu = 0, memory = 0, any = false;
  for (const p of pods) {
    const u = podUsage(p.metadata.name);
    if (u) {
      any = true;
      cpu += parseCPU(u.cpu);
      memory += parseMem(u.memory);
    }
  }
  return any ? { cpu: `${cpu}m`, memory } : null;
}

/** Names referencing a ConfigMap / Secret. */
export function usedBy(kind, name) {
  const refers = (spec) => {
    const env = (spec.env || []).some((e) => {
      const r = kind === "ConfigMap" ? e.valueFrom?.configMapKeyRef : e.valueFrom?.secretKeyRef;
      return r?.name === name;
    });
    const envFrom = (spec.envFrom || []).some((e) => (kind === "ConfigMap" ? e.configMapRef : e.secretRef)?.name === name);
    const vol = (spec.volumes || []).some((v) => (kind === "ConfigMap" ? v.configMap : v.secret) === name);
    return env || envFrom || vol;
  };
  const out = [];
  for (const d of state.all.deployments || []) if (refers(d.spec.template.spec)) out.push({ kind: "Deployment", name: d.metadata.name });
  for (const d of state.all.daemonsets || []) if (refers(d.spec.template.spec)) out.push({ kind: "DaemonSet", name: d.metadata.name });
  for (const c of state.all.cronjobs || []) if (refers(c.spec.jobTemplate.spec.template.spec)) out.push({ kind: "CronJob", name: c.metadata.name });
  return out;
}
