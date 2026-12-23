// What changed between two versions of an app, in two forms: as short changes
// ("VERSION 1.4.0 → 1.5.0", "memory limit 512Mi → 384Mi") and line by line, as
// YAML. In here are only data, no wording and no DOM (js/views/history.js puts
// the changes into words), so all of it can be tested with plain Node.
import { toYAML } from "./yaml.js";

// ------------------------------------------------------------ versions

// A rollback makes no new version: the old one gets the next number, so v1
// becomes v4 and there is no v1 any more. Only the time it was made stays.

/**
 * predecessor(versions, v) → the version that v is best compared with, or
 * undefined. versions: [{ rev, created }, …] with created in milliseconds.
 * If the number below is gone, it is the one that was made just before v.
 */
export function predecessor(versions, v) {
  const highest = (list, key) => list.reduce((best, x) => (!best || x[key] > best[key] ? x : best), undefined);
  const below = highest(versions.filter((x) => x.rev < v.rev), "rev");
  if (below?.rev === v.rev - 1) return below;
  return highest(versions.filter((x) => x.created < v.created), "created") || below;
}

/** broughtBack(versions, v) — has v got its number from a rollback? */
export const broughtBack = (versions, v) => versions.some((x) => x.rev < v.rev && x.created > v.created);

// ------------------------------------------------------------ settings

const RESTARTED = "flotilla.io/restartedAt"; // new with every "Restart"
const PROJECT = "flotilla.io/project";
const GENERATED = new Set(["pod-template-hash", RESTARTED]); // not set by a person

// The server's defaults: writing one of them down changes nothing.
const CHECK_DEFAULTS = { initialDelaySeconds: 0, periodSeconds: 5, timeoutSeconds: 1, failureThreshold: 3, successThreshold: 1 };
const SPEC_DEFAULTS = { restartPolicy: "Always", terminationGracePeriodSeconds: 10 };

const KNOWN = new Set(["command", "args", "workingDir", "source", "env", "envFrom", "ports", "readinessProbe", "livenessProbe",
  "resources", "volumes", "restartPolicy", "terminationGracePeriodSeconds", "nodeSelector"]);

const same = (a, b) => JSON.stringify(a) === JSON.stringify(b);
const byName = (list, value) => new Map((list || []).map((x) => [x.name, value(x)]));
const byKey = (object, skip) => new Map(Object.entries(object || {}).filter(([k]) => !skip?.has(k)));
const argsOf = (spec) => [...(spec.command || []), ...(spec.args || [])];

// References stay references: { secret: "shop/token" } means "the value of
// token in the secret shop", never the value itself.
function envValue({ value, valueFrom }) {
  if (valueFrom?.secretKeyRef) return { secret: `${valueFrom.secretKeyRef.name}/${valueFrom.secretKeyRef.key}` };
  if (valueFrom?.configMapKeyRef) return { config: `${valueFrom.configMapKeyRef.name}/${valueFrom.configMapKeyRef.key}` };
  return String(value ?? "");
}

function volumeValue(v) {
  if (v.persistent) return { volume: "persistent" };
  if (v.hostPath) return { volume: "host", value: v.hostPath };
  if (v.configMap) return { volume: "config", value: v.configMap };
  return v.secret ? { volume: "secret", value: v.secret } : { volume: "temp" };
}

function checkValue(probe) {
  if (!probe) return undefined;
  if (probe.httpGet) return { check: "http", value: probe.httpGet.path || "/", port: probe.httpGet.port };
  if (probe.tcpSocket) return { check: "tcp", port: probe.tcpSocket.port };
  return { check: "exec", value: probe.exec?.command || [] };
}

/**
 * diffTemplates(before, after) → what a person would call the changes between
 * two pod templates: [{ op, what, name, from, to }, …]
 *   op     "add", "remove", "change", or "restart" (a new version without new settings)
 *   what   which setting, e.g. "env" or "memoryLimit"
 *   name   which one of them, e.g. the variable
 *   from, to   text; { secret } or { config } for a reference; { volume, value };
 *              { check, value, port }; a list of arguments for "command";
 *              undefined for "nothing"
 */
export function diffTemplates(before, after) {
  const a = { ...SPEC_DEFAULTS, ...before?.spec };
  const b = { ...SPEC_DEFAULTS, ...after?.spec };
  const changes = [];
  const compare = (what, from, to, name) => {
    if (same(from, to)) return;
    changes.push({ op: from === undefined ? "add" : to === undefined ? "remove" : "change", what, name, from, to });
  };
  const compareAll = (what, from, to) => {
    for (const [name, value] of to) compare(what, from.get(name), value, name);
    for (const [name, value] of from) if (!to.has(name)) compare(what, value, undefined, name);
  };

  const git = { from: a.source?.git || {}, to: b.source?.git || {} };
  for (const [what, key] of [["repository", "url"], ["branch", "branch"], ["commit", "commit"], ["subdir", "subdir"], ["build", "build"], ["poll", "pollIntervalSeconds"]]) {
    compare(what, git.from[key] || undefined, git.to[key] || undefined);
  }
  changes.push(...diffCommand(argsOf(a), argsOf(b)));
  compare("workingDir", a.workingDir || undefined, b.workingDir || undefined);
  compareAll("env", byName(a.env, envValue), byName(b.env, envValue));
  const sources = (spec) => new Map((spec.envFrom || []).map(({ secretRef, configMapRef, prefix }) => {
    const ref = secretRef ? { secret: secretRef.name } : { config: configMapRef?.name };
    return [JSON.stringify([ref, prefix]), { ref, prefix }];
  }));
  const [fromSources, toSources] = [sources(a), sources(b)];
  for (const [key, { ref, prefix }] of toSources) if (!fromSources.has(key)) compare("envFrom", undefined, ref, prefix);
  for (const [key, { ref, prefix }] of fromSources) if (!toSources.has(key)) compare("envFrom", ref, undefined, prefix);
  compareAll("port", byName(a.ports, (p) => String(p.hostPort || "")), byName(b.ports, (p) => String(p.hostPort || "")));

  // The form sets one health check for both purposes: then it is one change.
  const checks = [a.readinessProbe, a.livenessProbe, b.readinessProbe, b.livenessProbe];
  const [readyFrom, aliveFrom, readyTo, aliveTo] = checks.map(checkValue);
  if (same(readyFrom, aliveFrom) && same(readyTo, aliveTo)) compare("health", readyFrom, readyTo);
  else {
    compare("readiness", readyFrom, readyTo);
    compare("liveness", aliveFrom, aliveTo);
  }
  for (const [what, from, to] of [["readiness", checks[0], checks[2]], ["liveness", checks[1], checks[3]]]) {
    if (!from || !to) continue; // a new or removed check is one change, not six
    for (const [key, usual] of Object.entries(CHECK_DEFAULTS)) compare(what, String(from[key] || usual), String(to[key] || usual), key);
  }

  for (const [what, group, key] of [["cpu", "requests", "cpu"], ["memory", "requests", "memory"], ["cpuLimit", "limits", "cpu"], ["memoryLimit", "limits", "memory"]]) {
    compare(what, a.resources?.[group]?.[key], b.resources?.[group]?.[key]);
  }
  compareAll("volume", byName(a.volumes, volumeValue), byName(b.volumes, volumeValue));
  compare("restartPolicy", a.restartPolicy, b.restartPolicy);
  compare("gracePeriod", String(a.terminationGracePeriodSeconds), String(b.terminationGracePeriodSeconds));
  compareAll("nodeSelector", byKey(a.nodeSelector), byKey(b.nodeSelector));
  const labels = [before?.metadata?.labels, after?.metadata?.labels];
  compare("project", labels[0]?.[PROJECT], labels[1]?.[PROJECT]);
  compareAll("label", ...labels.map((l) => byKey(l, new Set([...GENERATED, PROJECT]))));
  compareAll("annotation", byKey(before?.metadata?.annotations, GENERATED), byKey(after?.metadata?.annotations, GENERATED));

  // Settings that are newer than this code are still mentioned, never dropped.
  const text = (v) => (v === undefined || typeof v === "string" ? v : JSON.stringify(v));
  for (const key of new Set([...Object.keys(a), ...Object.keys(b)])) if (!KNOWN.has(key)) compare("other", text(a[key]), text(b[key]), key);
  if (!changes.length && templateYAML(before) !== templateYAML(after)) changes.push({ op: "change", what: "other" });

  const restarted = after?.metadata?.annotations?.[RESTARTED];
  if (restarted && restarted !== before?.metadata?.annotations?.[RESTARTED]) changes.unshift({ op: "restart", what: "restart", to: restarted });
  return changes;
}

// Changed arguments one by one: "--workers 2 → 4" says more than two long
// command lines that look the same.
function diffCommand(from, to) {
  const whole = [{ op: "change", what: "command", from, to }];
  if (same(from, to)) return [];
  if (from[0] !== to[0]) return whole; // another program
  const changes = [];
  const add = (removed, added, name) => {
    if (!removed.length && !added.length) return;
    changes.push({
      op: !removed.length ? "add" : !added.length ? "remove" : "change", what: "command", name,
      from: removed.length ? removed : undefined, to: added.length ? added : undefined,
    });
  };
  const isOption = (s) => s?.startsWith("-");
  let i = 0, j = 0;
  for (const [x, y] of [...align(from, to), [from.length, to.length]]) {
    if (i < x && j < y && isOption(from[i - 1]) && !isOption(from[i]) && !isOption(to[j])) {
      add([from[i]], [to[j]], from[i - 1]); // the option has another value
      i++;
      j++;
    }
    add(from.slice(i, x), to.slice(j, y));
    i = x + 1;
    j = y + 1;
  }
  return changes.length > 3 ? whole : changes;
}

// Leaves out what is empty: "requests: {}" says nothing.
function tidy(object) {
  const kept = Object.entries(object || {}).filter(([, v]) => v !== undefined && !(v && typeof v === "object" && !Object.keys(v).length));
  return kept.length ? Object.fromEntries(kept) : undefined;
}

/** templateYAML(template) → all settings of a version as YAML, without what flotilla adds by itself. */
export function templateYAML(template) {
  const { labels, annotations } = template?.metadata || {};
  const spec = template?.spec || {};
  const { requests, limits } = spec.resources || {};
  // The server also sends an empty value for a variable that comes from a secret.
  const env = (spec.env || []).map((e) => (e.valueFrom && !e.value ? { name: e.name, valueFrom: e.valueFrom } : e));
  return toYAML(tidy({
    metadata: tidy({ labels: Object.fromEntries(byKey(labels, GENERATED)), annotations: Object.fromEntries(byKey(annotations, GENERATED)) }),
    spec: tidy({ ...spec, env, resources: tidy({ requests: tidy(requests), limits: tidy(limits) }) }),
  }) || {});
}

// ------------------------------------------------------------ lines

// align finds the longest common subsequence of two lists: [[i, j], …] are the
// positions of the items that both have.
function align(a, b) {
  const pairs = [];
  let start = 0, endA = a.length, endB = b.length;
  while (start < endA && start < endB && a[start] === b[start]) pairs.push([start, start++]);
  while (endA > start && endB > start && a[endA - 1] === b[endB - 1]) { endA--; endB--; }
  const n = endA - start, m = endB - start;
  if (n * m < 4e6) { // beyond that it would only keep the browser busy
    const best = Array.from({ length: n + 1 }, () => new Uint32Array(m + 1)); // for the rests of both lists
    for (let i = n - 1; i >= 0; i--) {
      for (let j = m - 1; j >= 0; j--) best[i][j] = a[start + i] === b[start + j] ? best[i + 1][j + 1] + 1 : Math.max(best[i + 1][j], best[i][j + 1]);
    }
    for (let i = 0, j = 0; i < n && j < m;) {
      if (a[start + i] === b[start + j]) pairs.push([start + i++, start + j++]);
      else if (best[i + 1][j] >= best[i][j + 1]) i++;
      else j++;
    }
  }
  while (endA < a.length) pairs.push([endA++, endB++]);
  return pairs;
}

/**
 * diffLines(before, after) → every line of both texts, in reading order:
 * [{ op: "same" | "del" | "add", a, b, text, parts }]
 *   a, b    its number in the old and in the new text, counted from 1
 *   parts   [{ text, changed }] when a similar line took its place, so that
 *           only the words that differ need to be marked
 */
export function diffLines(before, after) {
  const [a, b] = [before, after].map((text) => text.replace(/\n$/, "").split("\n"));
  const rows = [];
  let i = 0, j = 0;
  for (const [x, y] of [...align(a, b), [a.length, b.length]]) {
    while (i < x) rows.push({ op: "del", a: i + 1, text: a[i++] });
    while (j < y) rows.push({ op: "add", b: j + 1, text: b[j++] });
    if (x < a.length) rows.push({ op: "same", a: ++i, b: ++j, text: a[x] });
  }
  for (let from = 0, to; from < rows.length; from = to) {
    to = from + 1;
    if (rows[from].op === "same") continue;
    while (to < rows.length && rows[to].op !== "same") to++;
    if (rows[from].op === rows[to - 1].op) settle(rows, from, to);
    else markWords(rows.slice(from, to));
  }
  return rows;
}

const indentOf = (row) => row.text.search(/\S|$/);

// A block that was only added (or only removed) can often be placed in more
// than one way, e.g. from the second line of one list item to the first line of
// the next. Move it to where it starts with the least indentation.
function settle(rows, from, to) {
  let best = 0;
  for (let k = 1; k <= from && rows[from - k].op === "same" && rows[from - k].text === rows[to - k].text; k++) {
    if (indentOf(rows[from - k]) < indentOf(rows[from - best])) best = k;
  }
  if (!best) return;
  const { op } = rows[from];
  const [own, other] = op === "add" ? ["b", "a"] : ["a", "b"];
  const numbers = rows.slice(from - best, from).map((r) => r[other]);
  for (let k = from - best; k < to; k++) {
    const row = { op, [own]: rows[k][own], text: rows[k].text };
    rows[k] = k < to - best ? row : { ...row, op: "same", [other]: numbers.shift() };
  }
}

// "1.4.0", "shop-web" and "server.js" are one word each: marking only the "4"
// would be exact, but harder to read.
const wordsOf = (text) => text.match(/[\p{L}\p{N}_]+([.-][\p{L}\p{N}_]+)*|\s+|./gu) || [];
const keyOf = (text) => /^[\s-]*[^\s:]+:(?= )/.exec(text)?.[0];

// Pairs removed lines with the added lines that took their place: the same key
// with another value, or a text that has at least half of its words in common.
function markWords(rows) {
  const added = rows.filter((r) => r.op === "add");
  for (const row of rows) {
    if (row.op !== "del") continue;
    const old = wordsOf(row.text);
    for (let k = 0; k < Math.min(added.length, 20); k++) {
      const words = wordsOf(added[k].text);
      const pairs = align(old, words);
      const common = pairs.reduce((sum, [x]) => sum + old[x].trim().length, 0);
      const key = keyOf(row.text);
      const similar = common * 2 >= Math.max(row.text.trim().length, added[k].text.trim().length);
      if (!similar && !(key && key === keyOf(added[k].text))) continue;
      row.parts = partsOf(old, new Set(pairs.map(([x]) => x)));
      added[k].parts = partsOf(words, new Set(pairs.map(([, y]) => y)));
      added.splice(0, k + 1); // pairs never cross each other
      break;
    }
  }
}

function partsOf(words, kept) {
  const parts = [];
  words.forEach((text, i) => {
    const changed = !kept.has(i), last = parts[parts.length - 1];
    if (last?.changed === changed) last.text += text;
    else parts.push({ text, changed });
  });
  return parts;
}

/**
 * fold(rows, context) → [{ hidden, rows }, …]: the same rows in groups. Groups
 * of unchanged lines that are not near a change are hidden.
 */
export function fold(rows, context = 3) {
  const near = rows.map(() => false);
  rows.forEach((row, i) => {
    if (row.op !== "same") near.fill(true, Math.max(0, i - context), i + context + 1);
  });
  const groups = [];
  rows.forEach((row, i) => {
    const last = groups[groups.length - 1];
    if (last?.hidden === !near[i]) last.rows.push(row);
    else groups.push({ hidden: !near[i], rows: [row] });
  });
  // Unfolding one or two lines costs more attention than reading them.
  for (const g of groups) if (g.rows.length < 3) g.hidden = false;
  return groups;
}

/**
 * excerpt(from, to, max) → [from, to]; long texts are cut down to the place
 * where they differ: ["…?page=1", "…?page=2"].
 */
export function excerpt(from, to, max = 60) {
  const [a, b] = [[...from], [...to]]; // by characters, not to cut an emoji in half
  if (a.length <= max && b.length <= max) return [from, to];
  const shorter = Math.min(a.length, b.length);
  let start = 0, end = 0;
  while (start < shorter && a[start] === b[start]) start++;
  while (end < shorter - start && a[a.length - 1 - end] === b[b.length - 1 - end]) end++;
  const lead = Math.max(0, start - 12), tail = Math.max(0, end - 12); // keep a little around it
  return [a, b].map((s) => {
    const until = Math.min(s.length - tail, lead + max);
    return (lead ? "…" : "") + s.slice(lead, until).join("") + (until < s.length ? "…" : "");
  });
}
