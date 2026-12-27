import test from "node:test";
import assert from "node:assert/strict";
import { niceScale, timeTicks, splitGaps, smoothLine, glide, nearest, stack } from "../static/js/chartmath.js";

const GB = 2 ** 30, MB = 2 ** 20;

test("scales end on a round gridline above the peak", () => {
  assert.deepEqual(niceScale(0.83), { max: 1, ticks: [0.5, 1] });
  assert.deepEqual(niceScale(3.7), { max: 4, ticks: [1, 2, 3, 4] });
  assert.deepEqual(niceScale(100), { max: 100, ticks: [50, 100] });
  assert.deepEqual(niceScale(0), { max: 1, ticks: [0.5, 1] }, "nothing used yet");
});

test("memory uses the biggest unit that fits", () => {
  const units = [GB, MB];
  assert.deepEqual(niceScale(1.3 * GB, { units }).ticks, [0.5 * GB, GB, 1.5 * GB]);
  assert.deepEqual(niceScale(700 * MB, { units }).ticks, [200 * MB, 400 * MB, 600 * MB, 800 * MB]);
});

test("a scale never goes beyond what there is", () => {
  const { max, ticks } = niceScale(15.2 * GB, { units: [GB], cap: 15.7 * GB });
  assert.equal(max, 15.7 * GB);
  assert.deepEqual(ticks, [5 * GB, 10 * GB, 15 * GB]);
});

test("every peak fits its scale and gets 2 to 5 lines", () => {
  for (let peak = 0.0013; peak < 1e6; peak *= 1.37) {
    const { max, ticks } = niceScale(peak);
    assert.ok(max >= peak * (1 - 1e-9), `${peak} > ${max}`);
    assert.ok(ticks.length >= 2 && ticks.length <= 5, `${peak}: ${ticks}`);
  }
});

test("time labels are round and inside the chart", () => {
  const from = Date.UTC(2026, 11, 23, 10, 3, 20) / 1000;
  const ticks = timeTicks(from, from + 1800);
  assert.ok(ticks.length >= 3 && ticks.length <= 6);
  for (const t of ticks) {
    assert.equal(t % 300, 0);
    assert.ok(t >= from && t <= from + 1800);
  }
});

test("a pause in the measurements splits the line", () => {
  const runs = splitGaps([[0, 1], [5, 1], [10, 1], [500, 2], [505, 2]], 60);
  assert.deepEqual(runs.map((r) => r.length), [3, 2]);
  assert.deepEqual(splitGaps([], 60), []);
});

test("the curve goes through every point and never overshoots", () => {
  const pts = [[0, 50], [10, 50], [20, 10], [30, 90], [40, 90], [50, 0]];
  const d = smoothLine(pts);
  assert.ok(d.startsWith("M0,50"));
  // sample every Bezier piece: values must stay between its two ends
  const pieces = d.slice(1).split("C").map((s) => s.trim().split(/[ ,]/).map(Number));
  let [x0, y0] = pieces[0];
  pieces.slice(1).forEach(([x1, y1, x2, y2, x3, y3], i) => {
    assert.deepEqual([x3, y3], pts[i + 1]);
    for (let k = 0; k <= 1; k += 0.05) {
      const y = (1 - k) ** 3 * y0 + 3 * (1 - k) ** 2 * k * y1 + 3 * (1 - k) * k * k * y2 + k ** 3 * y3;
      assert.ok(y >= Math.min(y0, y3) - 0.2 && y <= Math.max(y0, y3) + 0.2, `piece ${i}: ${y}`);
      assert.ok(x1 >= x0 && x2 <= x3);
    }
    [x0, y0] = [x3, y3];
  });
  assert.equal(smoothLine([]), "");
});

test("gliding starts exactly where the last picture was", () => {
  const W = 600, H = 100;
  const before = { t0: 0, t1: 1000, max: 4 }, after = { t0: 50, t1: 1050, max: 8 };
  const [a, , , d, e, f] = glide(before, after, W, H);
  const at = (view, t, v) => [((t - view.t0) / (view.t1 - view.t0)) * W, H - (v / view.max) * H];
  for (const [t, v] of [[100, 0], [500, 3], [1000, 4]]) {
    const [x, y] = at(after, t, v), want = at(before, t, v);
    assert.ok(Math.abs(a * x + e - want[0]) < 1e-6);
    assert.ok(Math.abs(d * y + f - want[1]) < 1e-6);
  }
  assert.equal(glide({ t0: 0, t1: 10, max: 1 }, { t0: 100, t1: 200, max: 1 }, W, H), null, "nothing in common");
});

test("the nearest measurement", () => {
  const pts = [[0, 1], [10, 1], [20, 1]];
  assert.deepEqual([-5, 4, 6, 14, 16, 99].map((t) => nearest(pts, t)), [0, 0, 1, 1, 2, 2]);
  assert.equal(nearest([[7, 1]], 3), 0);
});

const tops = (blocks, gap, room) => stack(blocks.map(([want, size]) => ({ want, size })), gap, room).map((y) => +y.toFixed(3));

test("blocks with enough space stand where they want to be", () => {
  assert.deepEqual(tops([[100, 40], [300, 60]], 10, 500), [80, 270]);
  assert.deepEqual(tops([], 10, 500), []);
});

test("blocks that would overlap share the difference", () => {
  assert.deepEqual(tops([[200, 40], [200, 40]], 10, 500), [155, 205]);
  assert.deepEqual(tops([[200, 40], [200, 40], [200, 40]], 10, 500), [130, 180, 230]);
  assert.deepEqual(tops([[300, 40], [100, 40]], 10, 500), [155, 205], "the order stays, whatever they want");
});

test("a block pushed away makes room for the ones after it", () => {
  const y = tops([[50, 40], [60, 40], [105, 40], [400, 40]], 10, 500);
  for (let i = 1; i < y.length; i++) assert.ok(y[i] - y[i - 1] >= 50 - 1e-6, `${y}`);
  assert.equal(y[3], 380, "the last one is not disturbed");
});

test("blocks stay inside the room they have", () => {
  assert.deepEqual(tops([[0, 40], [500, 40]], 10, 500), [0, 460]);
  assert.deepEqual(tops([[490, 40], [500, 40]], 10, 500), [410, 460]);
  assert.deepEqual(tops([[0, 40], [0, 40]], 10, 60), [0, 50], "too little room: one below another from the top");
});
