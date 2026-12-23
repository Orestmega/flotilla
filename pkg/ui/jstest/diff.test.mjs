// Tests for version comparisons. Run with: node --test "pkg/ui/jstest/*.test.mjs"
import test from "node:test";
import assert from "node:assert/strict";
import { predecessor, broughtBack, diffTemplates, templateYAML, diffLines, fold, excerpt } from "../static/js/diff.js";

// A template with something of everything; with(...) returns a changed copy.
const BASE = {
  metadata: { labels: { app: "web", "pod-template-hash": "1f2e" }, annotations: { "flotilla.io/restartedAt": "2026-01-01T10:00:00Z", note: "x" } },
  spec: {
    command: ["node", "server.js", "--workers", "2"],
    env: [{ name: "VERSION", value: "1.4.0" }, { name: "MODE", value: "" }, { name: "TOKEN", value: "", valueFrom: { secretKeyRef: { name: "shop", key: "token" } } }],
    envFrom: [{ configMapRef: { name: "common" } }],
    ports: [{ name: "http" }],
    readinessProbe: { httpGet: { path: "/healthz", port: "http" }, periodSeconds: 2 },
    livenessProbe: { httpGet: { path: "/healthz", port: "http" }, periodSeconds: 5, initialDelaySeconds: 10 },
    resources: { requests: { cpu: "250m", memory: "128Mi" }, limits: { memory: "512Mi" } },
    volumes: [{ name: "data", persistent: {} }, { name: "tmp", emptyDir: {} }],
    restartPolicy: "Always",
    terminationGracePeriodSeconds: 10,
    workingDir: "C:\\apps\\web",
  },
};
const changed = (edit) => {
  const copy = structuredClone(BASE);
  edit(copy.spec, copy.metadata);
  return copy;
};
const diff = (edit) => diffTemplates(BASE, changed(edit)).map(({ op, what, name, from, to }) => [op, what, name, from, to]);

// ------------------------------------------------------------ versions

test("a version is compared with the one it replaced, also after rollbacks", () => {
  // [number, made as number]; the times are in the order in which they were made
  const history = (...list) => list.map(([rev, made]) => ({ rev, made, created: made * 1000 }));
  const compared = (versions) => Object.fromEntries(versions.map((v) => [v.rev, predecessor(versions, v)?.rev]));
  assert.deepEqual(compared(history([3, 3], [2, 2], [1, 1])), { 3: 2, 2: 1, 1: undefined });
  assert.deepEqual(compared(history([4, 1], [3, 3], [2, 2])), { 4: 3, 3: 2, 2: 4 }, "v1 is v4 now");
  assert.deepEqual(compared(history([5, 2], [4, 4], [3, 3], [1, 1])), { 5: 4, 4: 3, 3: 5, 1: undefined }, "v2 is v5 now");
  assert.deepEqual(compared(history([12, 12], [11, 11], [10, 10])), { 12: 11, 11: 10, 10: undefined }, "older ones were deleted");
  assert.deepEqual(compared(history([5, 1], [3, 3])), { 5: 3, 3: 5 }, "v4 and v2 were deleted");

  const back = (versions) => versions.filter((v) => broughtBack(versions, v)).map((v) => v.rev);
  assert.deepEqual(back(history([3, 3], [2, 2], [1, 1])), []);
  assert.deepEqual(back(history([5, 2], [4, 4], [3, 3], [1, 1])), [5]);
});

// ------------------------------------------------------------ settings

test("equal templates have no changes", () => {
  assert.deepEqual(diff(() => {}), []);
});

test("variables: changed, added, removed", () => {
  assert.deepEqual(diff((s) => {
    s.env[0].value = "1.5.0";
    s.env[1] = { name: "SEARCH_INDEX", value: "on" };
  }), [
    ["change", "env", "VERSION", "1.4.0", "1.5.0"],
    ["add", "env", "SEARCH_INDEX", undefined, "on"],
    ["remove", "env", "MODE", "", undefined],
  ]);
  assert.deepEqual(diff((s) => { s.env.reverse(); }), [["change", "other", undefined, undefined, undefined]], "only another order");
});

test("references are shown as references", () => {
  assert.deepEqual(diff((s) => {
    s.env[1] = { name: "MODE", valueFrom: { configMapKeyRef: { name: "common", key: "mode" } } };
    s.env[2].valueFrom.secretKeyRef.key = "token2";
    s.envFrom = [{ secretRef: { name: "keys" }, prefix: "K_" }];
  }), [
    ["change", "env", "MODE", "", { config: "common/mode" }],
    ["change", "env", "TOKEN", { secret: "shop/token" }, { secret: "shop/token2" }],
    ["add", "envFrom", "K_", undefined, { secret: "keys" }],
    ["remove", "envFrom", undefined, { config: "common" }, undefined],
  ]);
});

test("the command: only the arguments that changed", () => {
  const command = (...args) => diff((s) => { s.command = args; });
  assert.deepEqual(command("node", "server.js", "--workers", "4"), [["change", "command", "--workers", ["2"], ["4"]]]);
  assert.deepEqual(command("node", "app.js", "--workers", "2"), [["change", "command", undefined, ["server.js"], ["app.js"]]]);
  assert.deepEqual(command("node", "server.js", "--workers", "2", "--port", "80"), [["add", "command", undefined, undefined, ["--port", "80"]]]);
  assert.deepEqual(command("node", "server.js"), [["remove", "command", undefined, ["--workers", "2"], undefined]]);
  assert.deepEqual(command("node", "server.js", "--workers", "4", "--verbose"),
    [["change", "command", "--workers", ["2"], ["4"]], ["add", "command", undefined, undefined, ["--verbose"]]]);
  assert.deepEqual(command("node", "server.js", "--workers"), [["remove", "command", undefined, ["2"], undefined]]);
  assert.deepEqual(command("node", "server.js", "--workers", "--fast"), [["change", "command", undefined, ["2"], ["--fast"]]]);
  assert.deepEqual(command("python", "server.py"), [["change", "command", undefined, BASE.spec.command, ["python", "server.py"]]], "another program");
});

test("arguments may move from command to args", () => {
  const move = (s) => { s.args = s.command.splice(1); };
  assert.deepEqual(diff(move), [["change", "other", undefined, undefined, undefined]]);
  assert.deepEqual(diff((s) => { move(s); s.args[2] = "3"; }), [["change", "command", "--workers", ["2"], ["3"]]]);
});

test("the source in Git", () => {
  const git = (commit, branch = "main") => changed((s) => { s.source = { git: { url: "https://example.com/web.git", branch, commit } }; });
  assert.deepEqual(diffTemplates(git("aaa"), git("bbb")), [{ op: "change", what: "commit", name: undefined, from: "aaa", to: "bbb" }]);
  assert.deepEqual(diffTemplates(BASE, git("aaa")).map((c) => [c.op, c.what, c.to]), [["add", "repository", "https://example.com/web.git"], ["add", "branch", "main"], ["add", "commit", "aaa"]]);
});

test("health checks: one change when both checks change alike", () => {
  const path = (p, path_) => { p.httpGet.path = path_; };
  const http = (value) => ({ check: "http", value, port: "http" });
  assert.deepEqual(diff((s) => { path(s.readinessProbe, "/"); path(s.livenessProbe, "/"); }), [["change", "health", undefined, http("/healthz"), http("/")]]);
  assert.deepEqual(diff((s) => { path(s.readinessProbe, "/ready"); }), [["change", "readiness", undefined, http("/healthz"), http("/ready")]]);
  assert.deepEqual(diff((s) => { delete s.readinessProbe; delete s.livenessProbe; }), [["remove", "health", undefined, http("/healthz"), undefined]]);
  assert.deepEqual(diff((s) => { s.livenessProbe = { tcpSocket: { port: "http" }, periodSeconds: 5, initialDelaySeconds: 10 }; }), [["change", "liveness", undefined, http("/healthz"), { check: "tcp", port: "http" }]]);
  assert.deepEqual(diff((s) => { s.livenessProbe.exec = { command: ["node", "check.js"] }; delete s.livenessProbe.httpGet; }), [["change", "liveness", undefined, http("/healthz"), { check: "exec", value: ["node", "check.js"] }]]);
  assert.deepEqual(diff((s) => { s.readinessProbe.periodSeconds = 10; s.livenessProbe.failureThreshold = 3; }), [["change", "readiness", "periodSeconds", "2", "10"]], "3 is the default anyway");
});

test("resources, volumes, ports and the rest", () => {
  assert.deepEqual(diff((s, m) => {
    s.resources.limits = { memory: "384Mi", cpu: "1" };
    delete s.resources.requests.cpu;
    s.volumes = [{ name: "data", hostPath: "D:\\data" }, { name: "cfg", configMap: "common" }];
    s.ports = [{ name: "http", hostPort: 8080 }, { name: "admin" }];
    s.restartPolicy = "OnFailure";
    s.terminationGracePeriodSeconds = 30;
    s.nodeSelector = { zone: "a" };
    s.workingDir = "";
    m.labels["flotilla.io/project"] = "shop";
    m.labels.tier = "front";
    m.annotations.note = "y";
  }), [
    ["remove", "workingDir", undefined, "C:\\apps\\web", undefined],
    ["change", "port", "http", "", "8080"],
    ["add", "port", "admin", undefined, ""],
    ["remove", "cpu", undefined, "250m", undefined],
    ["add", "cpuLimit", undefined, undefined, "1"],
    ["change", "memoryLimit", undefined, "512Mi", "384Mi"],
    ["change", "volume", "data", { volume: "persistent" }, { volume: "host", value: "D:\\data" }],
    ["add", "volume", "cfg", undefined, { volume: "config", value: "common" }],
    ["remove", "volume", "tmp", { volume: "temp" }, undefined],
    ["change", "restartPolicy", undefined, "Always", "OnFailure"],
    ["change", "gracePeriod", undefined, "10", "30"],
    ["add", "nodeSelector", "zone", undefined, "a"],
    ["add", "project", undefined, undefined, "shop"],
    ["add", "label", "tier", undefined, "front"],
    ["change", "annotation", "note", "x", "y"],
  ]);
});

test("defaults that are written down change nothing", () => {
  const short = { spec: { command: ["a"], readinessProbe: { tcpSocket: { port: "http" } } } };
  const long = { spec: { command: ["a"], restartPolicy: "Always", terminationGracePeriodSeconds: 10, readinessProbe: { tcpSocket: { port: "http" }, periodSeconds: 5, timeoutSeconds: 1, failureThreshold: 3, successThreshold: 1 } } };
  assert.deepEqual(diffTemplates(short, long).map((c) => c.what), ["other"]);
});

test("a restart is a restart, not a changed annotation", () => {
  const again = "2026-01-02T10:00:00Z";
  assert.deepEqual(diff((s, m) => { m.annotations["flotilla.io/restartedAt"] = again; }), [["restart", "restart", undefined, undefined, again]]);
  assert.deepEqual(diff((s, m) => { delete m.annotations["flotilla.io/restartedAt"]; }), [], "going back to a version from before the restart");
  assert.deepEqual(diff((s, m) => { m.labels["pod-template-hash"] = "ffff"; }), [], "generated");
});

test("settings that this code does not know are mentioned", () => {
  assert.deepEqual(diff((s) => { s.user = "nobody"; s.sandbox = { net: false }; }), [["add", "other", "user", undefined, "nobody"], ["add", "other", "sandbox", undefined, '{"net":false}']]);
  assert.deepEqual(diff((s) => { s.ports[0].protocol = "udp"; }), [["change", "other", undefined, undefined, undefined]]);
});

test("the way back is the mirror image", () => {
  const next = changed((s) => { s.env.push({ name: "A", value: "1" }); s.env[0].value = "2"; s.command.push("-v"); });
  const flip = { add: "remove", remove: "add", change: "change" };
  assert.deepEqual(diffTemplates(next, BASE), diffTemplates(BASE, next).map((c) => ({ ...c, op: flip[c.op], from: c.to, to: c.from })));
});

test("settings as YAML, without generated and empty parts", () => {
  assert.equal(templateYAML({
    metadata: { labels: { app: "web", "pod-template-hash": "1f2e" }, annotations: { "flotilla.io/restartedAt": "2026-01-01T10:00:00Z" } },
    spec: { command: ["node", "a.js"], env: [{ name: "MB", value: "24" }, { name: "TOKEN", value: "", valueFrom: { secretKeyRef: { name: "shop", key: "token" } } }, { name: "EMPTY", value: "" }], resources: { requests: {} }, volumes: [{ name: "tmp", emptyDir: {} }], ports: [] },
  }), `metadata:
  labels:
    app: web
spec:
  command:
  - node
  - a.js
  env:
  - name: MB
    value: "24"
  - name: TOKEN
    valueFrom:
      secretKeyRef:
        key: token
        name: shop
  - name: EMPTY
    value: ""
  volumes:
  - emptyDir: {}
    name: tmp
`);
});

// ------------------------------------------------------------ lines

const show = (rows) => rows.map((r) => ({ same: " ", del: "-", add: "+" })[r.op] + (r.parts ? r.parts.map((p) => (p.changed ? `[${p.text}]` : p.text)).join("") : r.text));

test("changed words are marked, new lines are not", () => {
  const rows = diffLines("env:\n- name: VERSION\n  value: 1.4.0\nend: 1\n", "env:\n- name: VERSION\n  value: 1.10.0\n- name: X\n  value: y\nend: 1\n");
  assert.deepEqual(show(rows), [" env:", " - name: VERSION", "-  value: [1.4.0]", "+  value: [1.10.0]", "+- name: X", "+  value: y", " end: 1"]);
  assert.deepEqual(rows.map((r) => [r.a, r.b]), [[1, 1], [2, 2], [3, undefined], [undefined, 3], [undefined, 4], [undefined, 5], [4, 6]]);
});

test("different lines are not compared word by word", () => {
  assert.deepEqual(show(diffLines("a\nfirst thing\nb", "a\nsomething else entirely\nb")), [" a", "-first thing", "+something else entirely", " b"]);
  assert.deepEqual(show(diffLines("run: one two three", "run: one 2 three")), ["-run: one [two] three", "+run: one [2] three"]);
});

test("a new list item is one block, also between similar ones", () => {
  const item = (name) => `- emptyDir: {}\n  name: ${name}\n`;
  assert.deepEqual(show(diffLines(`v:\n${item("b")}${item("c")}`, `v:\n${item("a")}${item("b")}${item("c")}`)), [" v:", "+- emptyDir: {}", "+  name: a", " - emptyDir: {}", "   name: b", " - emptyDir: {}", "   name: c"]);
  const removed = diffLines(`v:\n${item("a")}${item("b")}`, `v:\n${item("b")}`);
  assert.deepEqual(show(removed), [" v:", "-- emptyDir: {}", "-  name: a", " - emptyDir: {}", "   name: b"]);
  assert.deepEqual(removed.map((r) => [r.a, r.b]), [[1, 1], [2, undefined], [3, undefined], [4, 2], [5, 3]]);
});

test("both texts can be read from the rows, whatever changed", () => {
  let seed = 7;
  const random = (n) => (seed = (seed * 48271) % 2147483647) % n;
  const text = (n) => Array.from({ length: n }, () => " ".repeat(random(3)) + "abc"[random(3)]).join("\n");
  for (let k = 0; k < 500; k++) {
    const [a, b] = [text(1 + random(12)), text(1 + random(12))];
    const rows = diffLines(a, b);
    const side = (op, key) => rows.filter((r) => r.op !== op).map((r, i) => (assert.equal(r[key], i + 1), r.text)).join("\n");
    assert.equal(side("add", "a"), a);
    assert.equal(side("del", "b"), b);
  }
});

test("unchanged parts are folded", () => {
  const text = Array.from({ length: 30 }, (_, i) => `line ${i}`);
  const groups = (edit, context) => fold(diffLines(text.join("\n"), text.map((l, i) => edit[i] ?? l).join("\n")), context).map((g) => (g.hidden ? -1 : 1) * g.rows.length);
  assert.deepEqual(groups({ 10: "x" }), [-7, 8, -16]);
  assert.deepEqual(groups({ 10: "x", 18: "y" }), [-7, 8, 1, 8, -8], "a single line is not worth folding");
  assert.deepEqual(groups({ 2: "x" }, 1), [1, 4, -26]);
  assert.deepEqual(groups({}), [-30]);
});

test("long texts are cut down to the difference", () => {
  assert.deepEqual(excerpt("1.4.0", "1.5.0"), ["1.4.0", "1.5.0"]);
  const url = "https://shop.example.com/api/v1/products/search?category=books&limit=";
  assert.deepEqual(excerpt(url + "10", url + "20"), ["…books&limit=10", "…books&limit=20"]);
  assert.deepEqual(excerpt("a".repeat(50) + "X" + "b".repeat(50), "a".repeat(50) + "b".repeat(50)), ["…" + "a".repeat(12) + "X" + "b".repeat(12) + "…", "…" + "a".repeat(12) + "b".repeat(12) + "…"]);
  for (const s of excerpt("🙂".repeat(80), "🙃".repeat(80), 10)) assert.equal([...s].length, 11);
});
