// Cluster map: every computer with the instances running on it, grouped by
// app, and live traffic lines from services (and their routes) to the
// instances that serve them.
import { h, mount, patch, fmtCPU, fmtMem, parseCPU, parseMem, emptyState, pill } from "../dom.js";
import { icon } from "../icons.js";
import { t } from "../i18n.js";
import { state, podOwner, podStatus, podUsage, ownerHref, machine, ingressLabel } from "../state.js";
import { enc } from "../api.js";
import { pageHeader } from "./common.js";

const SVG = "http://www.w3.org/2000/svg";

/** The colour class of an instance. */
function podState(p) {
  const s = podStatus(p);
  if (s === "Terminating") return "term";
  if (["CrashLoopBackOff", "StartError", "Failed", "OOMKilled", "Unschedulable"].includes(s)) return "bad";
  if (s === "Running" && p.status.ready) return "ok";
  return "start";
}

/** Instances worth drawing: running, starting, failing or stopping (not finished jobs). */
function livePods() {
  return state.pods.filter((p) => p.status.phase !== "Succeeded" &&
    !(p.status.phase === "Failed" && (p.metadata.ownerReferences || []).some((r) => r.kind === "Job")));
}

const pct = (used, cap) => (cap > 0 ? Math.min(100, Math.round((used / cap) * 100)) : 0);
const level = (p) => (p >= 85 ? "bad" : p >= 65 ? "warn" : "ok");

export function render(root) {
  const tip = h("div", { class: "map-tip hidden" });
  const svg = document.createElementNS(SVG, "svg");
  svg.setAttribute("class", "map-links");
  const body = h("div", { class: "map-cols" });
  const map = h("div", { class: "map" }, svg, body, tip);
  mount(root, pageHeader(t("nav.map"), t("map.subtitle")), map, legend());

  let focus = null; // {kind: "svc"|"pod", id}
  const links = new Map(); // id -> path element

  function draw() {
    const pods = livePods();
    if (!state.nodes.length && !pods.length) {
      patch(body, emptyState("map", t("map.empty"), t("map.emptyHint")));
      drawLinks();
      return;
    }
    patch(body,
      h("div", { class: "map-col map-entries" }, h("div", { class: "map-title" }, icon("globe", 13), t("map.entries")), servicesColumn()),
      h("div", { class: "map-col map-nodes" }, h("div", { class: "map-title" }, icon("server", 13), t("map.computers")), nodesColumn(pods)));
    requestAnimationFrame(drawLinks);
  }

  // ---------------------------------------------------------- services

  function servicesColumn() {
    if (!state.services.length) return h("div", { class: "map-none" }, t("map.noServices"));
    return state.services.map((s) => {
      const routes = state.ingresses.flatMap((ing) => ing.spec.rules.flatMap((r) => r.paths
        .filter((p) => p.service === s.metadata.name).map((p) => ingressLabel(r.host, p.path))));
      const eps = s.status.endpoints || [];
      return h("a", {
        class: `map-svc ${eps.length ? "" : "down"}`, href: `#/services/${enc(s.metadata.name)}`, "data-svc": s.metadata.name, "data-key": s.metadata.name,
        onmouseenter: () => setFocus({ kind: "svc", id: s.metadata.name }), onmouseleave: () => setFocus(null),
      },
        h("div", { class: "row" }, icon("globe", 14), h("b", null, s.metadata.name), h("span", { class: "faint mono small" }, s.spec.ports.map((p) => ":" + p.port).join(" "))),
        routes.length ? h("div", { class: "map-routes" }, routes.map((r) => h("span", { class: "tag" }, icon("route", 10), h("span", { class: "clip" }, r)))) : null,
        h("div", { class: "faint small" }, eps.length ? t("map.backends", { n: eps.length }) : t("map.noBackends")));
    });
  }

  // ---------------------------------------------------------- computers

  function nodesColumn(pods) {
    const names = [...new Set([...state.nodes.map((n) => n.metadata.name), ...pods.map((p) => p.spec.nodeName).filter(Boolean)])];
    const waiting = pods.filter((p) => !p.spec.nodeName);
    const multi = names.length > 1;
    // Where each app runs, to warn about apps that live on one computer only.
    const homes = new Map();
    for (const p of pods) {
      const o = podOwner(p);
      if (!o || !p.spec.nodeName || podState(p) === "term") continue;
      const key = o.kind + "/" + o.name;
      if (!homes.has(key)) homes.set(key, new Set());
      homes.get(key).add(p.spec.nodeName);
    }
    return h("div", { class: "map-node-grid" },
      names.map((name) => nodeBox(name, pods.filter((p) => p.spec.nodeName === name), multi, homes)),
      waiting.length ? h("div", { class: "map-node waiting", "data-key": "__waiting" },
        h("div", { class: "map-node-head" }, h("span", { class: "row strong" }, icon("clock", 14), t("map.waiting"))),
        groups(waiting, false, homes)) : null);
  }

  function nodeBox(name, pods, multi, homes) {
    const n = state.nodes.find((x) => x.metadata.name === name);
    const used = state.metrics.nodes?.[name];
    const has = n ? machine(n) : {};
    const cpu = used ? pct(parseCPU(used.cpu), parseCPU(has.cpu)) : null;
    // older agents only tell what the computer offers to apps, which is no measure for all of its memory
    const ram = used && n?.status.machine?.memory ? pct(parseMem(used.memory), parseMem(has.memory)) : null;
    const down = n && n.status.state !== "Ready";
    const hot = cpu || 0;
    return h("div", { class: `map-node ${down ? "down" : ""} ${hot >= 85 ? "hot" : ""}`, "data-key": name },
      h("a", { class: "map-node-head", href: n ? `#/nodes/${enc(name)}` : null },
        h("span", { class: "row strong" }, icon("server", 14), name),
        down ? pill(t("map.offline"), "bad") : null,
        cpu !== null ? h("span", { class: "map-meters" }, meter("CPU", cpu, `${fmtCPU(parseCPU(used.cpu))} / ${fmtCPU(parseCPU(has.cpu))} CPU`),
          ram !== null ? meter("RAM", ram, `${fmtMem(parseMem(used.memory))} / ${fmtMem(parseMem(has.memory))}. ${t("map.ramHint")}`)
            : h("span", { class: "map-meter", title: t("map.ramHint") }, h("span", { class: "map-meter-label" }, "RAM"), fmtMem(parseMem(used.memory)))) : null),
      pods.length ? groups(pods, multi, homes) : h("div", { class: "map-none" }, t("map.idle")));
  }

  function meter(label, value, tip) {
    return h("span", { class: `map-meter ${level(value)}`, title: tip },
      h("span", { class: "map-meter-label" }, label), h("span", { class: "map-meter-bar" }, h("span", { style: { width: value + "%" } })), `${value}%`);
  }

  function groups(pods, multi, homes) {
    const byOwner = new Map();
    for (const p of pods) {
      const o = podOwner(p) || { kind: "Pod", name: p.metadata.name };
      const key = o.kind + "/" + o.name;
      if (!byOwner.has(key)) byOwner.set(key, { owner: o, pods: [] });
      byOwner.get(key).pods.push(p);
    }
    return h("div", { class: "map-groups" }, [...byOwner.entries()].sort().map(([key, g]) => {
      const onlyHere = multi && homes.get(key)?.size === 1 && g.owner.kind !== "DaemonSet";
      const href = ownerHref(g.owner);
      return h("div", { class: "map-group", "data-key": key },
        h("div", { class: "map-group-name" },
          href ? h("a", { href }, g.owner.name) : h("span", null, g.owner.name),
          onlyHere ? h("span", { class: "map-only", title: t("map.onlyHere") }, icon("alert", 11)) : null),
        h("div", { class: "map-dots" }, g.pods.sort((a, b) => a.metadata.name.localeCompare(b.metadata.name)).map(dot)));
    }));
  }

  function dot(p) {
    const name = p.metadata.name;
    return h("a", {
      class: `map-pod ${podState(p)}`, href: `#/pods/${enc(name)}`, "data-pod": name, "data-key": name,
      onmouseenter: (e) => { setFocus({ kind: "pod", id: name }); showTip(e.currentTarget, p); },
      onmouseleave: () => { setFocus(null); tip.classList.add("hidden"); },
    });
  }

  function showTip(el, p) {
    const u = podUsage(p.metadata.name);
    mount(tip,
      h("b", { class: "mono" }, p.metadata.name),
      h("div", null, t(`status.pod.${podStatus(p)}`, {}, podStatus(p))),
      u ? h("div", { class: "faint" }, `CPU ${fmtCPU(parseCPU(u.cpu))} · ${fmtMem(parseMem(u.memory))}`) : null,
      p.status.restartCount ? h("div", { class: "faint" }, t("map.restarts", { n: p.status.restartCount })) : null);
    const r = el.getBoundingClientRect(), m = map.getBoundingClientRect();
    tip.style.left = `${r.left - m.left + r.width / 2}px`;
    tip.style.top = `${r.top - m.top}px`;
    tip.classList.remove("hidden");
  }

  // ---------------------------------------------------------- traffic lines

  function setFocus(f) {
    focus = f;
    map.classList.toggle("focused", Boolean(f));
    map.querySelectorAll(".lit").forEach((el) => el.classList.remove("lit"));
    if (!f) return;
    for (const [id, path] of links) {
      const [svc, pod] = id.split("→");
      if ((f.kind === "svc" && svc === f.id) || (f.kind === "pod" && pod === f.id)) {
        path.classList.add("lit");
        map.querySelector(`[data-svc="${CSS.escape(svc)}"]`)?.classList.add("lit");
        map.querySelector(`[data-pod="${CSS.escape(pod)}"]`)?.classList.add("lit");
      }
    }
    if (f.kind === "pod") map.querySelector(`[data-pod="${CSS.escape(f.id)}"]`)?.classList.add("lit");
    if (f.kind === "svc") map.querySelector(`[data-svc="${CSS.escape(f.id)}"]`)?.classList.add("lit");
  }

  function drawLinks() {
    const m = map.getBoundingClientRect();
    svg.setAttribute("width", m.width);
    svg.setAttribute("height", m.height);
    const seen = new Set();
    for (const s of state.services) {
      const from = map.querySelector(`[data-svc="${CSS.escape(s.metadata.name)}"]`);
      if (!from) continue;
      const a = from.getBoundingClientRect();
      for (const ep of s.status.endpoints || []) {
        const to = map.querySelector(`[data-pod="${CSS.escape(ep.pod)}"]`);
        if (!to) continue;
        const b = to.getBoundingClientRect();
        const x1 = a.right - m.left, y1 = a.top - m.top + a.height / 2;
        const x2 = b.left - m.left + b.width / 2, y2 = b.top - m.top + b.height / 2;
        const dx = Math.max(40, (x2 - x1) / 2);
        const id = `${s.metadata.name}→${ep.pod}`;
        seen.add(id);
        let path = links.get(id);
        if (!path) {
          path = document.createElementNS(SVG, "path");
          path.setAttribute("class", "map-link");
          svg.appendChild(path);
          links.set(id, path);
        }
        path.setAttribute("d", `M${x1},${y1} C${x1 + dx},${y1} ${x2 - dx},${y2} ${x2},${y2}`);
      }
    }
    for (const [id, path] of links) {
      if (!seen.has(id)) {
        path.remove();
        links.delete(id);
      }
    }
    if (focus) setFocus(focus);
  }

  // The dashes flow towards the instances. Moving them redraws the whole
  // picture, so they move 30 times a second and not with every screen frame.
  const flow = setInterval(() => {
    if (links.size && !document.hidden && !matchMedia("(prefers-reduced-motion: reduce)").matches) svg.style.strokeDashoffset = String(-((performance.now() / 100) % 12));
  }, 33);
  const resize = new ResizeObserver(() => drawLinks());
  resize.observe(map);
  draw();
  return { update: draw, destroy: () => { clearInterval(flow); resize.disconnect(); } };
}

function legend() {
  const item = (cls, key) => h("span", { class: "row small" }, h("span", { class: `map-pod ${cls} static` }), t(key));
  return h("div", { class: "map-legend" },
    item("ok", "map.legendOk"), item("start", "map.legendStart"), item("bad", "map.legendBad"), item("term", "map.legendTerm"),
    h("span", { class: "row small" }, h("span", { class: "map-legend-line" }), t("map.legendTraffic")),
    h("span", { class: "row small" }, h("span", { class: "map-only" }, icon("alert", 11)), t("map.legendOnly")));
}
