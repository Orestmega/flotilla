import test from "node:test";
import assert from "node:assert/strict";
import { applyEvent, isHeartbeat, backoff, LISTS, SEALED } from "../static/js/live.js";

const pod = (name, resourceVersion, extra = {}) => ({ kind: "Pod", metadata: { name, resourceVersion }, ...extra });
const ev = (type, name, resourceVersion, extra) => ({ type, kind: "Pod", name, resourceVersion, object: pod(name, resourceVersion, extra) });
const names = (list) => list.map((o) => o.metadata.name);

test("new objects are inserted in name order", () => {
  let list = [];
  for (const [i, n] of ["web-2", "api-1", "web-1", "zed"].entries()) list = applyEvent(list, ev("ADDED", n, i + 1));
  assert.deepEqual(names(list), ["api-1", "web-1", "web-2", "zed"]);
});

test("a change replaces the object and leaves the others alone", () => {
  const list = [pod("a", 1), pod("b", 2), pod("c", 3)];
  const after = applyEvent(list, ev("MODIFIED", "b", 9, { status: { phase: "Running" } }));
  assert.equal(after[1].status.phase, "Running");
  assert.equal(after[0], list[0]);
  assert.equal(after[2], list[2]);
  assert.equal(list[1].status, undefined, "the old list is not touched");
});

test("news older than the list are ignored", () => {
  const list = [pod("a", 10)];
  assert.equal(applyEvent(list, ev("MODIFIED", "a", 7)), list);
  assert.equal(applyEvent(list, ev("MODIFIED", "a", 10)), list);
  assert.equal(applyEvent(list, ev("DELETED", "a", 9)), list, "it was created again since");
});

test("deleting", () => {
  const list = [pod("a", 1), pod("b", 2)];
  assert.deepEqual(names(applyEvent(list, ev("DELETED", "a", 5))), ["b"]);
  assert.equal(applyEvent(list, ev("DELETED", "gone", 5)), list);
});

test("replaying events over a list that already has them changes nothing", () => {
  const events = [ev("ADDED", "a", 1), ev("ADDED", "b", 2), ev("MODIFIED", "a", 3), ev("DELETED", "b", 4), ev("ADDED", "c", 5)];
  const once = events.reduce(applyEvent, []);
  assert.deepEqual(names(once), ["a", "c"]);
  assert.deepEqual(names(events.reduce(applyEvent, once)), ["a", "c"]);
});

test("a node that only reported in again is a heartbeat", () => {
  const node = (rv, beat, state = "Ready") => ({ kind: "Node", metadata: { name: "pc", resourceVersion: rv }, status: { state, lastHeartbeat: beat } });
  assert.equal(isHeartbeat(node(1, "10:00"), node(2, "10:03")), true);
  assert.equal(isHeartbeat(node(1, "10:00"), node(2, "10:03", "NotReady")), false);
  assert.equal(isHeartbeat(undefined, node(1, "10:00")), false);
  assert.equal(isHeartbeat(pod("a", 1), pod("a", 2)), false, "only nodes have one");
});

test("waiting longer after every failed attempt, up to a limit", () => {
  assert.deepEqual([0, 1, 2, 3, 4, 50].map(backoff), [1000, 2000, 4000, 8000, 15000, 15000]);
});

test("encrypted kinds have a list to read again", () => {
  for (const kind of SEALED) assert.ok(LISTS[kind], kind);
});
