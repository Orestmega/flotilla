// Tiny SVG charts: an area chart with hover tooltip and a sparkline.
const NS = "http://www.w3.org/2000/svg";
let gid = 0;

function el(name, attrs) {
  const e = document.createElementNS(NS, name);
  for (const [k, v] of Object.entries(attrs || {})) e.setAttribute(k, v);
  return e;
}

/**
 * areaChart({ series: [{label, color, points: [[t, v], ...]}], format, height, max })
 * Points use unix seconds for t. Returns a DOM element.
 */
export function areaChart({ series, format = (v) => String(v), height = 160, max, empty = "—" }) {
  const W = 600, H = height, PAD_T = 10, PAD_B = 18;
  const wrap = document.createElement("div");
  wrap.className = "chart";
  // patch() keeps the chart on screen while its data is unchanged
  wrap.dataset.sig = series.map((s) => `${s.label}:${s.points.length}:${(s.points[s.points.length - 1] || []).join(",")}`).join("|") + `:${height}:${max ?? ""}`;
  const all = series.flatMap((s) => s.points);
  if (all.length < 2) {
    wrap.classList.add("chart-empty");
    wrap.style.height = H + "px";
    wrap.textContent = empty;
    return wrap;
  }
  const t0 = Math.min(...all.map((p) => p[0]));
  const t1 = Math.max(...all.map((p) => p[0]));
  const vmax = max ?? Math.max(1e-9, ...all.map((p) => p[1])) * 1.15;
  const x = (t) => ((t - t0) / Math.max(1, t1 - t0)) * W;
  const y = (v) => PAD_T + (1 - Math.min(v, vmax) / vmax) * (H - PAD_T - PAD_B);

  const svg = el("svg", { viewBox: `0 0 ${W} ${H}`, preserveAspectRatio: "none", class: "chart-svg" });
  for (let i = 1; i <= 3; i++) {
    const gy = PAD_T + (i / 4) * (H - PAD_T - PAD_B);
    svg.appendChild(el("line", { x1: 0, x2: W, y1: gy, y2: gy, class: "grid" }));
  }
  for (const s of series) {
    if (s.points.length < 2) continue;
    const id = `g${++gid}`;
    const defs = el("defs");
    const grad = el("linearGradient", { id, x1: 0, y1: 0, x2: 0, y2: 1 });
    grad.appendChild(el("stop", { offset: "0", "stop-color": s.color, "stop-opacity": ".28" }));
    grad.appendChild(el("stop", { offset: "1", "stop-color": s.color, "stop-opacity": "0" }));
    defs.appendChild(grad);
    svg.appendChild(defs);
    const line = s.points.map((p, i) => `${i ? "L" : "M"}${x(p[0]).toFixed(1)},${y(p[1]).toFixed(1)}`).join("");
    const last = s.points[s.points.length - 1];
    svg.appendChild(el("path", { d: `${line}L${x(last[0]).toFixed(1)},${H - PAD_B}L${x(s.points[0][0]).toFixed(1)},${H - PAD_B}Z`, fill: `url(#${id})` }));
    svg.appendChild(el("path", { d: line, fill: "none", stroke: s.color, "stroke-width": 1.6, "vector-effect": "non-scaling-stroke", class: "chart-line" }));
  }
  const cursor = el("line", { x1: 0, x2: 0, y1: PAD_T, y2: H - PAD_B, class: "cursor" });
  svg.appendChild(cursor);
  wrap.appendChild(svg);

  const tip = document.createElement("div");
  tip.className = "chart-tip";
  wrap.appendChild(tip);
  const axis = document.createElement("div");
  axis.className = "chart-axis";
  axis.innerHTML = `<span>${fmtTime(t0)}</span><span>${format(vmax / 1.15)}</span><span>${fmtTime(t1)}</span>`;
  wrap.appendChild(axis);

  wrap.addEventListener("mousemove", (e) => {
    const r = wrap.getBoundingClientRect();
    const t = t0 + ((e.clientX - r.left) / r.width) * (t1 - t0);
    const rows = series.map((s) => {
      let best = s.points[0];
      for (const p of s.points) if (Math.abs(p[0] - t) < Math.abs(best[0] - t)) best = p;
      return [s, best];
    });
    const tx = x(rows[0][1][0]);
    cursor.setAttribute("x1", tx);
    cursor.setAttribute("x2", tx);
    cursor.style.opacity = 1;
    tip.innerHTML = `<div class="tip-time">${fmtTime(rows[0][1][0], true)}</div>` +
      rows.map(([s, p]) => `<div><span class="tip-dot" style="background:${s.color}"></span>${s.label}: <b>${format(p[1])}</b></div>`).join("");
    tip.style.opacity = 1;
    const px = (tx / W) * r.width;
    tip.style.left = Math.min(Math.max(px + 12, 0), r.width - tip.offsetWidth - 4) + "px";
  });
  wrap.addEventListener("mouseleave", () => { tip.style.opacity = 0; cursor.style.opacity = 0; });
  return wrap;
}

/** sparkline(values, color) — a tiny inline chart. */
export function sparkline(values, color = "var(--accent)", w = 80, h = 24) {
  const svg = el("svg", { width: w, height: h, viewBox: `0 0 ${w} ${h}`, class: "spark" });
  if (!values || values.length < 2) return svg;
  const max = Math.max(...values, 1e-9);
  const pts = values.map((v, i) => `${((i / (values.length - 1)) * w).toFixed(1)},${(h - 2 - (v / max) * (h - 4)).toFixed(1)}`);
  svg.appendChild(el("polyline", { points: pts.join(" "), fill: "none", stroke: color, "stroke-width": 1.5, "stroke-linejoin": "round" }));
  return svg;
}

function fmtTime(t, seconds = false) {
  const d = new Date(t * 1000);
  return d.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", second: seconds ? "2-digit" : undefined });
}
