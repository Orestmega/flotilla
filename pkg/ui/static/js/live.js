// Applying watch events to the lists kept in the browser. This module has no
// imports, so it can be tested with plain Node (see pkg/ui/jstest).

/** Which list every kind of the watch stream belongs to. */
export const LISTS = {
  Node: "nodes", Pod: "pods", Deployment: "deployments", DaemonSet: "daemonsets", ReplicaSet: "replicasets",
  Service: "services", Job: "jobs", CronJob: "cronjobs", Autoscaler: "autoscalers", ConfigMap: "configmaps",
  Secret: "secrets", Ingress: "ingresses", NotificationChannel: "notificationchannels", Project: "projects",
};

/**
 * Kinds that travel encrypted in the watch stream (it carries objects the way
 * they are stored). Their lists are read again instead.
 */
export const SEALED = new Set(["Secret", "NotificationChannel"]);

const version = (o) => Number(o?.metadata?.resourceVersion || 0);

/**
 * applyEvent(list, event) returns the list after the event: sorted by name,
 * like the server's. When there is nothing to change (the list already holds
 * a newer version of the object, or a deleted one is not there) the very same
 * array is returned, so callers can tell with ===.
 */
export function applyEvent(list, ev) {
  const i = list.findIndex((o) => o.metadata.name === ev.name);
  if (i >= 0 && version(list[i]) >= ev.resourceVersion) return list;
  if (ev.type === "DELETED") return i < 0 ? list : list.filter((_, k) => k !== i);
  if (i >= 0) return list.map((o, k) => (k === i ? ev.object : o));
  const at = list.findIndex((o) => o.metadata.name > ev.name);
  return at < 0 ? [...list, ev.object] : [...list.slice(0, at), ev.object, ...list.slice(at)];
}

/**
 * isHeartbeat(before, after): is the only news about a node that it is still
 * alive? That comes every few seconds and is no reason to redraw a page.
 */
export function isHeartbeat(before, after) {
  if (!before || after?.kind !== "Node") return false;
  const rest = (n) => JSON.stringify({ ...n, metadata: { ...n.metadata, resourceVersion: 0 }, status: { ...n.status, lastHeartbeat: 0 } });
  return rest(before) === rest(after);
}

/** How long to wait before connecting again: 1 s, 2 s, 4 s, ... up to 15 s. */
export const backoff = (attempt) => Math.min(15000, 1000 * 2 ** Math.min(attempt, 10));
