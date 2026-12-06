// Live cluster state: lists of every resource, refreshed on watch events.
import { get } from "./api.js";

export const state = {
  loaded: false,
  connected: false,
  nodes: [],
  pods: [],
  deployments: [],
  replicasets: [],
  services: [],
  events: [],
  info: {},
};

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

let inflight = null;
export async function refresh() {
  if (inflight) return inflight;
  inflight = (async () => {
    try {
      const [nodes, pods, deployments, replicasets, services, events] = await Promise.all(
        ["nodes", "pods", "deployments", "replicasets", "services", "events"].map((r) => get(`/api/v1/${r}`)));
      Object.assign(state, {
        nodes: nodes.items, pods: pods.items, deployments: deployments.items,
        replicasets: replicasets.items, services: services.items, events: events.items, loaded: true,
      });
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
  pending = setTimeout(() => { pending = null; refresh(); }, 200);
}

let source = null;
let timer = null;
export async function start() {
  state.info = await get("/api/v1/info").catch(() => ({}));
  await refresh();
  connect();
  timer = setInterval(refresh, 5000); // keeps ages, heartbeats and events fresh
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

// ------------------------------------------------------------ derived data

export const deployment = (name) => state.deployments.find((d) => d.metadata.name === name);
export const service = (name) => state.services.find((s) => s.metadata.name === name);
export const node = (name) => state.nodes.find((n) => n.metadata.name === name);
export const pod = (name) => state.pods.find((p) => p.metadata.name === name);

/** The deployment a pod belongs to (via its replica set), if any. */
export function podApp(p) {
  const ref = (p.metadata.ownerReferences || []).find((r) => r.kind === "ReplicaSet");
  if (!ref) return null;
  const rs = state.replicasets.find((r) => r.metadata.uid === ref.uid);
  const dref = rs && (rs.metadata.ownerReferences || []).find((r) => r.kind === "Deployment");
  return dref ? dref.name : null;
}

export function appPods(name) {
  return state.pods.filter((p) => podApp(p) === name);
}

export function appReplicaSets(d) {
  return state.replicasets
    .filter((rs) => (rs.metadata.ownerReferences || []).some((r) => r.uid === d.metadata.uid))
    .sort((a, b) => revision(b) - revision(a));
}

export const revision = (rs) => Number(rs.metadata.annotations?.["flotilla.io/revision"] || 0);

/** Services whose selector matches the app's pods. */
export function appServices(d) {
  const labels = d.spec.template.metadata.labels || {};
  return state.services.filter((s) => {
    const sel = s.spec.selector || {};
    const keys = Object.keys(sel);
    return keys.length > 0 && keys.every((k) => labels[k] === sel[k]);
  });
}

/** Pods selected by a service. */
export function servicePods(s) {
  const sel = s.spec.selector || {};
  return state.pods.filter((p) => Object.entries(sel).every(([k, v]) => (p.metadata.labels || {})[k] === v));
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

export function podStatus(p) {
  if (p.metadata.deletionTimestamp) return "Terminating";
  if (p.status.reason && !["Succeeded", "Failed"].includes(p.status.phase)) return p.status.reason;
  return p.status.phase || "Pending";
}

export function podProblem(p) {
  return ["CrashLoopBackOff", "Unschedulable", "Failed", "StartError"].includes(podStatus(p));
}

export function serviceURL(port) {
  return `http://${location.hostname}:${port}`;
}
