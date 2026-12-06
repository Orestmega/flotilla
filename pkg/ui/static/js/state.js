// Live cluster state: lists of every resource, refreshed on watch events.
import { get } from "./api.js";

const RESOURCES = ["nodes", "pods", "deployments", "daemonsets", "replicasets", "services", "jobs", "cronjobs",
  "autoscalers", "configmaps", "secrets", "ingresses", "notificationchannels", "projects"];
// Lists filtered by the selected project.
const PROJECT_SCOPED = ["pods", "deployments", "daemonsets", "replicasets", "services", "jobs", "cronjobs", "autoscalers", "configmaps", "secrets", "ingresses"];
export const PROJECT_LABEL = "flotilla.io/project";

export const state = {
  loaded: false,
  connected: false,
  events: [],
  info: {},
  metrics: { pods: {}, nodes: {}, cluster: [] },
  project: localStorage.getItem("flotilla.project") || "",
  all: {},
};
for (const r of RESOURCES) state[r] = [];

const listeners = new Set();
export function subscribe(fn) {
  listeners.add(fn);
  return () => listeners.delete(fn);
}
function notify() {
  for (const fn of listeners) {
    try { fn(); } catch (e) { console.error(e); }
  }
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

let inflight = null;
export async function refresh() {
  if (inflight) return inflight;
  inflight = (async () => {
    try {
      const [lists, events, metrics] = await Promise.all([
        Promise.all(RESOURCES.map((r) => get(`/api/v1/${r}`).then((l) => l.items).catch(() => []))),
        get("/api/v1/events").catch(() => ({ items: [] })),
        get("/api/v1/metrics").catch(() => null),
      ]);
      RESOURCES.forEach((r, i) => { state.all[r] = lists[i]; });
      state.events = events.items;
      if (metrics) state.metrics = metrics;
      if (state.project && !state.all.projects.some((p) => p.metadata.name === state.project)) state.project = "";
      applyProject();
      state.loaded = true;
      notify();
    } catch (e) {
      console.warn("refresh failed", e);
    } finally {
      inflight = null;
    }
  })();
  return inflight;
}

let pending = null;
function scheduleRefresh() {
  if (pending) return;
  pending = setTimeout(() => { pending = null; refresh(); }, 250);
}

let source = null;
let timer = null;
export async function start() {
  state.info = await get("/api/v1/info").catch(() => ({}));
  await refresh();
  connect();
  timer = setInterval(refresh, 5000); // keeps ages, metrics and events fresh
}

function connect() {
  source = new EventSource("/api/v1/watch");
  source.onopen = () => { state.connected = true; notify(); scheduleRefresh(); };
  source.onmessage = scheduleRefresh;
  source.onerror = () => { state.connected = false; notify(); };
}

export function stop() {
  source?.close();
  clearInterval(timer);
  state.loaded = false;
}

// ------------------------------------------------------------ lookups

const find = (list, name) => list.find((o) => o.metadata.name === name);
export const deployment = (name) => find(state.all.deployments || [], name);
export const daemonset = (name) => find(state.all.daemonsets || [], name);
export const service = (name) => find(state.all.services || [], name);
export const node = (name) => find(state.nodes, name);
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

export function appPods(name, kind = "Deployment") {
  return (state.all.pods || []).filter((p) => {
    const o = podOwner(p);
    return o && o.kind === kind && o.name === name;
  });
}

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

/** healthy | updating | degraded | stopped */
export function appStatus(d) {
  const want = d.spec.replicas ?? 1;
  const s = d.status;
  if (want === 0 && !s.replicas) return "stopped";
  if ((s.observedGeneration || 0) < (d.metadata.generation || 0) || s.updatedReplicas < want || s.replicas > s.updatedReplicas) return "updating";
  if (s.readyReplicas < want) return "degraded";
  return "healthy";
}

export function dsStatus(d) {
  const s = d.status;
  if (!s.desired) return "stopped";
  if (s.updated < s.desired) return "updating";
  if (s.ready < s.desired) return "degraded";
  return "healthy";
}

export function podStatus(p) {
  if (p.metadata.deletionTimestamp) return "Terminating";
  if (p.status.reason && !["Succeeded", "Failed"].includes(p.status.phase)) return p.status.reason;
  return p.status.phase || "Pending";
}

export function podProblem(p) {
  return ["CrashLoopBackOff", "Unschedulable", "StartError"].includes(podStatus(p)) ||
    (podStatus(p) === "Failed" && !(p.metadata.ownerReferences || []).some((r) => r.kind === "Job"));
}

export function serviceURL(port) {
  return `http://${location.hostname}:${port}`;
}

export function ingressURL(host, path) {
  const addr = state.info.ingress || "";
  const port = addr.split(":").pop();
  const h = host && !host.startsWith("*") ? host : location.hostname;
  return `http://${h}${port && port !== "80" ? ":" + port : ""}${path || "/"}`;
}

// ------------------------------------------------------------ metrics

export function podUsage(name) {
  return state.metrics.pods?.[name] || null;
}

/** Summed usage of a list of pods: {cpu: millicores, memory: bytes}. */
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
  return any ? { cpu, memory } : null;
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
