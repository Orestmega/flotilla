// Live charts of a single series: how much CPU or memory something has used.
//
// A chart is one element that stays on the page. update() gives it new
// measurements, and it glides from what it showed to its new state: the curve
// moves left, and when the scale changes, the curve and its gridlines
// stretch together.
import { niceScale, timeTicks, splitGaps, smoothLine, glide, nearest } from "./chartmath.js";
import { beat } from "./motion.js";
import { locale } from "./i18n.js";

const NS = "http://www.w3.org/2000/svg";
const W = 600; // drawing units; the browser stretches them to the real width
const MIN_SPAN = 300; // a young series fills only part of the chart instead of being stretched
const GAP = 60; // seconds without a measurement that interrupt the line (e.g. a sleeping laptop)
const STALE = 20; // seconds after which the last measurement is not "now" any more
const GLIDE = { duration: 700, easing: "cubic-bezier(.3, 0, .2, 1)" }; // keep in sync with --glide in style.css

function svg(name, attrs) {
  const e = document.createElementNS(NS, name);
  for (const [k, v] of Object.entries(attrs || {})) e.setAttribute(k, v);
  return e;
}

function el(tag, cls, text) {
  const e = document.createElement(tag);
  if (cls) e.className = cls;
  if (text) e.textContent = text;
  return e;
}

/** Keep one element per value: positions glide, new ones fade in, old ones go. */
function syncTicks(box, known, values, make, position) {
  for (const [v, e] of known) {
    if (values.includes(v)) continue;
    e.remove();
    known.delete(v);
  }
  for (const v of values) {
    let e = known.get(v);
    if (!e) {
      e = make(v);
      known.set(v, e);
      box.appendChild(e);
    }
    position(e, v);
  }
}

const clock = (t, seconds) => new Date(t * 1000).toLocaleTimeString(locale(), { hour: "2-digit", minute: "2-digit", second: seconds ? "2-digit" : undefined });

/**
 * liveChart({ tone, label, format, units, floor, height, words }) creates a chart.
 *   tone    "cpu" or "mem": the colour that measure has everywhere
 *   format  value -> text for the tooltip and the current value
 *   axis    value -> text for the gridlines, when that should be shorter
 *   units   sizes the gridlines may be multiples of, the biggest first
 *   floor   the scale never ends below this, so that noise stays small
 *   words   { waiting, peak } texts
 * Returns { el, head, update, explain }. update(points, { now, cap }) takes
 * [[unix seconds, value], ...]; explain(text) says why there is nothing to see.
 */
export function liveChart({ tone, label, format, axis = format, units, floor = 0, height = 148, words = {} }) {
  const root = el("div", "chart no-data");
  root.dataset.tone = tone;
  root._keep = true;
  root.tabIndex = 0;
  root.setAttribute("role", "img");
  root.setAttribute("aria-label", label);
  root.style.setProperty("--h", `${height}px`);

  const yAxis = el("div", "chart-y");
  const plot = el("div", "chart-plot");
  const grid = el("div", "chart-grid");
  const frame = el("div", "chart-frame"); // cuts off what glides out of the chart
  const picture = svg("svg", { viewBox: `0 0 ${W} ${height}`, preserveAspectRatio: "none", "aria-hidden": "true" });
  const curve = svg("g");
  const area = svg("path", { class: "chart-area" });
  const line = svg("path", { class: "chart-line" });
  const dots = svg("path", { class: "chart-dots" }); // what was measured once between two gaps
  curve.append(area, line, dots);
  picture.append(curve);
  frame.append(picture);
  const end = el("i", "chart-end");
  const cursor = el("i", "chart-cursor");
  const mark = el("i", "chart-mark");
  const tip = el("div", "chart-tip");
  const tipValue = el("b"), tipTime = el("span");
  tip.append(tipValue, tipTime);
  const waiting = el("div", "chart-waiting", words.waiting);
  plot.append(grid, frame, cursor, end, mark, tip, waiting);
  const xAxis = el("div", "chart-x");
  root.append(yAxis, plot, xAxis);

  const headNow = el("b"), headPeak = el("span", "faint");
  const head = el("div", "chart-head");
  head.dataset.tone = tone;
  head.append(el("i", "chart-key"), el("span", "chart-name", label), headNow, headPeak);
  head._keep = true;

  let view = null; // what is on screen: {t0, t1, max, points}
  let at = -1; // the point under the cursor
  let pointer = null; // where the mouse is, 0..1 of the width
  let gliding = null; // the running animation of the curve
  const gridLines = new Map(), yLabels = new Map(), xLabels = new Map();

  const px = (t) => ((t - view.t0) / (view.t1 - view.t0)) * 100; // % of the width
  const py = (v) => (1 - Math.min(v, view.max) / view.max) * height; // pixels from the top

  function explain(text) { waiting.textContent = text || ""; }

  function update(points, { now = 0, cap } = {}) {
    root.classList.toggle("no-data", points.length < 2);
    if (points.length < 2) {
      view = null;
      headNow.textContent = "";
      headPeak.textContent = "";
      explain(words.waiting); // what was wrong before is over
      return;
    }
    const last = points[points.length - 1];
    const t1 = Math.max(last[0], now);
    if (view && view.points.length === points.length && view.t1 === t1 && view.cap === cap) return;
    const peak = points.reduce((m, p) => Math.max(m, p[1]), 0);
    const scale = niceScale(Math.max(peak * 1.06, floor), { units, cap: cap || Infinity });
    const before = view;
    view = { t0: Math.min(points[0][0], t1 - MIN_SPAN), t1, max: scale.max, points, cap };

    const paths = splitGaps(points, GAP).map((run) => run.map(([t, v]) => [(px(t) / 100) * W, py(v)]));
    const top = paths.map(smoothLine);
    line.setAttribute("d", top.filter((_, i) => paths[i].length > 1).join(""));
    dots.setAttribute("d", top.filter((_, i) => paths[i].length === 1).join(""));
    area.setAttribute("d", top.map((d, i) => `${d}L${paths[i][paths[i].length - 1][0]},${height}L${paths[i][0][0]},${height}Z`).join(""));
    const move = before && glide(before, view, W, height);
    gliding?.cancel();
    if (move && !matchMedia("(prefers-reduced-motion: reduce)").matches) {
      const [sx, , , sy, tx, ty] = move;
      // Nearly always the curve just moves on: then the finished picture is
      // shifted, which costs almost nothing. When the scale changes, the curve
      // is drawn anew for every frame, so that its line stays equally thick.
      gliding = Math.max(Math.abs(sx - 1), Math.abs(sy - 1)) < 0.02
        ? picture.animate({ transform: [`translate(${(tx / W) * 100}cqw, ${ty}px) scale(${sx}, ${sy})`, "translate(0cqw, 0px) scale(1, 1)"] }, GLIDE)
        : curve.animate({ transform: [`matrix(${move.join(",")})`, "matrix(1,0,0,1,0,0)"] }, GLIDE);
    }

    // Transforms here as well: other ways to move things would have the whole
    // page laid out for every frame, and this comes back every few seconds.
    const down = (e, v) => { e.style.transform = `translateY(${Math.round(py(v))}px)`; };
    syncTicks(grid, gridLines, scale.ticks, () => el("i"), down);
    syncTicks(yAxis, yLabels, scale.ticks, (v) => el("span", "", axis(v)), down);
    syncTicks(xAxis, xLabels, timeTicks(view.t0, view.t1), (t) => el("span", "", clock(t)), (e, t) => {
      e.style.transform = `translateX(${px(t)}cqw)`;
      e.classList.toggle("off", px(t) < 4 || px(t) > 96);
    });

    const live = t1 - last[0] <= STALE;
    end.style.left = `${px(last[0])}%`;
    end.style.transform = `translateY(${py(last[1])}px)`;
    root.classList.toggle("live", live);
    if (live && before) beat(end, 250);
    headNow.textContent = live ? format(last[1]) : "—";
    headPeak.textContent = words.peak ? `${words.peak} ${format(peak)}` : "";
    root.setAttribute("aria-label", `${label}: ${headNow.textContent}. ${headPeak.textContent}`);
    if (pointer !== null) point(nearest(points, view.t0 + pointer * (view.t1 - view.t0)));
    else if (at >= 0) point(Math.min(at, points.length - 1));
  }

  /** Show the measurement with this index; -1 hides the cursor. */
  function point(i) {
    at = i;
    root.classList.toggle("pointing", i >= 0);
    if (i < 0 || !view) return;
    const [t, v] = view.points[i];
    const x = px(t);
    for (const e of [cursor, mark, tip]) e.style.left = `${x}%`;
    mark.style.top = `${py(v)}px`;
    tip.classList.toggle("flip", x > 60);
    tipValue.textContent = format(v);
    tipTime.textContent = clock(t, true);
  }

  plot.addEventListener("pointermove", (e) => {
    if (!view) return;
    const r = plot.getBoundingClientRect();
    pointer = Math.min(1, Math.max(0, (e.clientX - r.left) / r.width));
    point(nearest(view.points, view.t0 + pointer * (view.t1 - view.t0)));
  });
  plot.addEventListener("pointerleave", () => { pointer = null; point(-1); });
  root.addEventListener("keydown", (e) => {
    if (!view) return;
    const n = view.points.length;
    const from = at < 0 ? n - 1 : at;
    const to = { ArrowLeft: from - 1, ArrowRight: from + 1, PageUp: from - 12, PageDown: from + 12, Home: 0, End: n - 1 }[e.key];
    if (to === undefined) return;
    e.preventDefault();
    point(Math.min(n - 1, Math.max(0, to)));
  });
  root.addEventListener("blur", () => { if (pointer === null) point(-1); });

  return { el: root, head, update, explain };
}
