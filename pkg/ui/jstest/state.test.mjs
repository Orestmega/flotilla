import test from "node:test";
import assert from "node:assert/strict";
import "./i18n-setup.mjs";
import { state, appStatus, dsStatus, readyCount, podStatus, podProblem, problems } from "../static/js/state.js";

const NOW = Date.parse("2026-12-24T12:00:00Z");
const ago = (seconds) => new Date(NOW - seconds * 1000).toISOString();

/** Shows the dashboard one app and its instances, all of them of the newest version. */
function cluster(t, pods, { want = pods.length, revision = 1, ready, ...status } = {}) {
  t.mock.timers.enable({ apis: ["Date"], now: NOW });
  const d = {
    metadata: { name: "shop", uid: "d", generation: 1 },
    spec: { replicas: want },
    status: { observedGeneration: 1, revision, replicas: pods.length, updatedReplicas: pods.length, readyReplicas: ready ?? pods.filter((p) => p.ready).length, ...status },
  };
  state.all.replicasets = [{ metadata: { uid: "rs", name: "shop-1", ownerReferences: [{ kind: "Deployment", name: "shop", uid: "d" }] } }];
  state.pods = state.all.pods = pods.map(({ created = 5, deleted, ...s }, i) => ({
    metadata: { name: `shop-1-${i}`, creationTimestamp: ago(created), deletionTimestamp: deleted ? ago(1) : undefined, ownerReferences: [{ kind: "ReplicaSet", uid: "rs" }] },
    spec: {},
    status: s,
  }));
  return d;
}

test("an app that keeps crashing needs attention all the time, not only between two attempts", (t) => {
  const failed = { created: 300, phase: "Running", ready: false, restartCount: 3, lastExitCode: 3 };
  const stages = {
    "waits for the next attempt": { ...failed, reason: "CrashLoopBackOff", message: "back-off 8s restarting process (Exited, exit code 3)" },
    "is being prepared": { ...failed, reason: "Preparing", message: "fetching source code from Git" },
    "runs for two seconds": { ...failed, ready: true, startedAt: ago(2) },
    "runs, but does not answer yet": { ...failed, startedAt: ago(30) },
  };
  for (const [name, pod] of Object.entries(stages)) {
    const d = cluster(t, [pod]);
    assert.equal(appStatus(d), "down", name);
    assert.equal(readyCount(d), 0, name);
    const [p, ...more] = problems();
    assert.equal(more.length, 0, name);
    assert.deepEqual([p.reason, p.app], ["CrashLoopBackOff", { kind: "Deployment", name: "shop" }], name);
    assert.ok(p.detail, name);
    assert.notEqual(podStatus(state.pods[0]), "Running", name);
    t.mock.timers.reset();
  }
});

test("an app that has recovered is well again", (t) => {
  const d = cluster(t, [{ created: 300, phase: "Running", ready: true, restartCount: 3, lastExitCode: 3, startedAt: ago(12) }]);
  assert.deepEqual([appStatus(d), readyCount(d), problems()], ["healthy", 1, []]);
});

test("a crash of last week is not the reason why an app does not answer now", (t) => {
  const d = cluster(t, [{ created: 1e6, phase: "Running", ready: false, restartCount: 1, lastExitCode: 3, startedAt: ago(6e5) }]);
  assert.deepEqual([appStatus(d), podStatus(state.pods[0]), problems()], ["down", "Starting", []]);
});

test("after a restart of flotilla, an app with old crashes is well at once", (t) => {
  // the agent keeps the number of restarts, but not the last exit code
  const d = cluster(t, [{ created: 1e6, phase: "Running", ready: true, restartCount: 7, startedAt: ago(1) }]);
  assert.deepEqual([appStatus(d), problems()], ["healthy", []]);
});

test("an app that could not start is well as soon as it runs", (t) => {
  const failed = { created: 300, restartCount: 2, lastExitCode: -1 };
  cluster(t, [{ ...failed, phase: "Pending", ready: false, reason: "Preparing", message: "fetching source code from Git" }]);
  assert.equal(problems()[0].reason, "StartError");
  t.mock.timers.reset();
  const d = cluster(t, [{ ...failed, phase: "Running", ready: true, startedAt: ago(1) }]);
  assert.deepEqual([appStatus(d), problems()], ["healthy", []]);
});

test("a new app is starting, and needs attention only when that takes too long", (t) => {
  const cases = [
    [{ phase: "Pending" }, "starting"],
    [{ created: 90, phase: "Pending" }, "down"], // no agent has taken it
    [{ created: 900, phase: "Pending", reason: "Preparing", message: "building: npm ci" }, "starting"], // a build may take long
    [{ created: 900, phase: "Running", ready: false, startedAt: ago(20) }, "starting"],
    [{ created: 900, phase: "Running", ready: false, startedAt: ago(90) }, "down"],
    [{ phase: "Pending", reason: "Unschedulable", message: "no room" }, "down"],
    [{ phase: "Running", ready: true, startedAt: ago(1) }, "healthy"],
  ];
  for (const [pod, want] of cases) {
    const d = cluster(t, [pod]);
    assert.equal(appStatus(d), want, JSON.stringify(pod));
    t.mock.timers.reset();
  }
});

test("one more instance does not make an app unwell while it starts", (t) => {
  const old = { created: 900, phase: "Running", ready: true, startedAt: ago(900) };
  assert.equal(appStatus(cluster(t, [old, { phase: "Running", ready: false, startedAt: ago(3) }], { revision: 4 })), "starting");
  t.mock.timers.reset();
  assert.equal(appStatus(cluster(t, [old, { ...old, ready: false }], { revision: 4 })), "degraded");
});

test("restarting the only instance does not look like a failure", (t) => {
  const leaves = { created: 900, deleted: true, phase: "Running", ready: true, startedAt: ago(900) };
  for (const next of [[], [{ phase: "Pending" }]]) {
    assert.equal(appStatus(cluster(t, [leaves, ...next], { want: 1, ready: 0, replicas: 1, updatedReplicas: 1 })), "starting");
    t.mock.timers.reset();
  }
});

test("an app on every computer follows the same rules", (t) => {
  cluster(t, [{ phase: "Running", ready: false, startedAt: ago(3) }, { phase: "Running", ready: true, lastExitCode: 1, startedAt: ago(3) }]);
  const [starting, crashed] = state.all.pods.map((p) => ({ ...p, metadata: { ...p.metadata, ownerReferences: [{ kind: "DaemonSet", name: "log" }] } }));
  const ds = (ready, desired = 1) => ({ metadata: { name: "log" }, status: { desired, updated: desired, ready } });
  for (const [pod, want] of [[starting, "starting"], [crashed, "down"]]) {
    state.all.pods = [pod];
    assert.equal(dsStatus(ds(pod.status.ready ? 1 : 0)), want);
  }
  assert.equal(dsStatus(ds(0, 0)), "stopped");
});

test("an update replaces an older version, unless the new one does not work", (t) => {
  const works = { created: 900, phase: "Running", ready: true, startedAt: ago(900) };
  const crashes = { phase: "Running", ready: false, lastExitCode: 1, reason: "CrashLoopBackOff", message: "back-off 1s restarting process (Exited, exit code 1)" };
  const cases = [
    [2, { phase: "Pending" }, works, "updating"],
    [2, works, crashes, "updating"], // the new version is there to repair this
    [2, crashes, works, "stuck"],
    [1, { phase: "Pending" }, works, "healthy"], // the first version replaces nothing
  ];
  for (const [revision, fresh, old, want] of cases) {
    const d = cluster(t, [fresh, old], { want: 1, revision, updatedReplicas: 1 });
    state.all.replicasets.push({ metadata: { uid: "old", name: "shop-0", ownerReferences: [{ kind: "Deployment", name: "shop", uid: "d" }] } });
    state.all.pods[1].metadata.ownerReferences[0].uid = "old";
    state.all.replicasets.forEach((rs, i) => { rs.metadata.annotations = { "flotilla.io/revision": String(2 - i) }; });
    assert.equal(appStatus(d), want, JSON.stringify(fresh));
    t.mock.timers.reset();
  }
});

test("somebody who may not see the instances is told what the server says", (t) => {
  const d = cluster(t, [], { want: 2, ready: 2, replicas: 2, updatedReplicas: 2 });
  assert.deepEqual([appStatus(d), readyCount(d)], ["healthy", 2]);
  d.status.readyReplicas = 1;
  assert.equal(appStatus(d), "degraded");
});

test("a new app has no instances until its commit is known", (t) => {
  const d = cluster(t, []);
  d.status = { replicas: 0, updatedReplicas: 0, readyReplicas: 0 };
  d.spec.replicas = 1;
  d.metadata.creationTimestamp = ago(5);
  assert.equal(appStatus(d), "starting");
  d.metadata.creationTimestamp = ago(500);
  assert.equal(appStatus(d), "down");
});

test("an instance that is being stopped is not a problem", (t) => {
  cluster(t, [{ deleted: true, phase: "Running", ready: true, lastExitCode: 3, startedAt: ago(1) }]);
  assert.equal(podStatus(state.pods[0]), "Terminating");
  assert.equal(podProblem(state.pods[0]), null);
});
