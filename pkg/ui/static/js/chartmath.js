// The arithmetic behind the charts and the cluster map: axes, curves, the glide
// from one state to the next, places. No imports and no DOM, so it can be tested
// with plain Node (see pkg/ui/jstest).

/**
 * niceScale(peak, {units, cap, lines}) picks a scale with round gridlines for
 * values up to peak: {max, ticks}. Lines are multiples of 1, 2 or 5 of the
 * biggest unit that fits (e.g. gigabytes, then megabytes). cap is the most
 * the values can ever be, such as the memory a computer has.
 */
export function niceScale(peak, { units = [1], cap = Infinity, lines = 4 } = {}) {
  const top = Math.min(peak > 0 ? peak : 0, cap) || units[units.length - 1];
  const unit = units.find((u) => top >= u) ?? units[units.length - 1];
  const raw = top / unit / lines;
  const mag = 10 ** Math.floor(Math.log10(raw) + 1e-9);
  const step = [1, 2, 5, 10].map((s) => s * mag).find((s) => s >= raw * (1 - 1e-9)) * unit;
  const max = Math.min(Math.ceil(top / step - 1e-9) * step, cap);
  const ticks = [];
  for (let i = 1; i * step <= max * (1 + 1e-9); i++) ticks.push(+(i * step).toPrecision(12));
  return { max, ticks };
}

const MINUTES = [1, 2, 5, 10, 15, 30, 60];

/** timeTicks(from, to, most) returns round clock times (unix seconds) between two moments. */
export function timeTicks(from, to, most = 6) {
  const span = Math.max(1, to - from);
  const step = (MINUTES.find((m) => span / (m * 60) <= most) || 120) * 60;
  const zone = new Date(to * 1000).getTimezoneOffset() * 60;
  const out = [];
  for (let at = Math.ceil((from - zone) / step) * step + zone; at <= to; at += step) out.push(at);
  return out;
}

/** splitGaps(points, max) cuts a series where nothing was measured for more than max seconds. */
export function splitGaps(points, max) {
  const out = [];
  let run = [];
  for (const p of points) {
    if (run.length && p[0] - run[run.length - 1][0] > max) {
      out.push(run);
      run = [];
    }
    run.push(p);
  }
  if (run.length) out.push(run);
  return out;
}

const r1 = (v) => Math.round(v * 10) / 10;

/**
 * smoothLine([[x, y], ...]) is an SVG path through all points. The curve is
 * monotone between neighbours (Fritsch-Carlson), so it never swings above or
 * below what was measured.
 */
export function smoothLine(pts) {
  const n = pts.length;
  if (!n) return "";
  let d = `M${r1(pts[0][0])},${r1(pts[0][1])}`;
  if (n === 1) return `${d}h0.1`;
  const dx = [], slope = [];
  for (let i = 0; i < n - 1; i++) {
    dx.push(pts[i + 1][0] - pts[i][0] || 1e-6);
    slope.push((pts[i + 1][1] - pts[i][1]) / dx[i]);
  }
  const m = [slope[0]];
  for (let i = 1; i < n - 1; i++) {
    const a = slope[i - 1], b = slope[i];
    // the harmonic mean, or flat at a turning point
    m.push(a * b <= 0 ? 0 : (3 * (dx[i - 1] + dx[i])) / ((2 * dx[i] + dx[i - 1]) / a + (dx[i] + 2 * dx[i - 1]) / b));
  }
  m.push(slope[n - 2]);
  for (let i = 0; i < n - 1; i++) {
    const [x0, y0] = pts[i], [x1, y1] = pts[i + 1], third = dx[i] / 3;
    d += `C${r1(x0 + third)},${r1(y0 + m[i] * third)} ${r1(x1 - third)},${r1(y1 - m[i + 1] * third)} ${r1(x1)},${r1(y1)}`;
  }
  return d;
}

/**
 * glide(before, after, width, base) is the transform that makes a freshly
 * drawn plot look exactly like the previous one did; animating it back to
 * nothing moves the chart smoothly to its new state. before and after are
 * {t0, t1, max}; base is the y of the zero line.
 */
export function glide(before, after, width, base) {
  const span = before.t1 - before.t0;
  if (!(span > 0) || !(after.t1 > after.t0) || after.t0 > before.t1) return null; // nothing in common
  const sx = (after.t1 - after.t0) / span;
  const tx = ((after.t0 - before.t0) / span) * width;
  const sy = after.max / before.max;
  return [sx, 0, 0, sy, tx, base * (1 - sy)];
}

/** nearest(points, t) finds the point measured closest to time t (points are sorted). */
export function nearest(points, t) {
  let lo = 0, hi = points.length - 1;
  while (hi - lo > 1) {
    const mid = (lo + hi) >> 1;
    if (points[mid][0] < t) lo = mid;
    else hi = mid;
  }
  return Math.abs(points[lo][0] - t) <= Math.abs(points[hi][0] - t) ? lo : hi;
}

/**
 * stack([{want, size}], gap, room) puts blocks one below another, in this
 * order, each with its middle as near as it gets to where it wants to be.
 * Returns their tops, from 0 to room (or below, if they need more).
 */
export function stack(blocks, gap, room) {
  let need = 0;
  const least = blocks.map(({ size }) => { const top = need; need += size + gap; return top; }); // with no space to spare
  // How far below that each would like to be. This may only grow from block to
  // block; those for whom it does not stay together and share the difference.
  const groups = [];
  blocks.forEach(({ want, size }, i) => {
    let g = { sum: want - size / 2 - least[i], n: 1 };
    for (let above = groups.at(-1); above && above.sum / above.n > g.sum / g.n; above = groups.at(-1)) {
      groups.pop();
      g = { sum: above.sum + g.sum, n: above.n + g.n };
    }
    groups.push(g);
  });
  const most = Math.max(0, room - (need - gap));
  return groups.flatMap((g) => Array(g.n).fill(Math.min(most, Math.max(0, g.sum / g.n)))).map((down, i) => least[i] + down);
}
