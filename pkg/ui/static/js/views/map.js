// Cluster map: services on the left, computers with the instances of apps on
// the right. Every instance is a dot on the edge of its computer, and a line of
// flowing dashes leads to it from each service that sends it traffic. So the
// lines have the space between the two columns for themselves.
import { h, mount, patch, fmtCPU, fmtMem, parseCPU, parseMem, emptyState, pill, avatar, loadBar, share } from "../dom.js";
import { icon } from "../icons.js";
import { t } from "../i18n.js";
import { state, podOwner, podStatus, podUsage, usageOf, ownerHref, machine, ingressLabel, servicePods } from "../state.js";
import { shortName } from "../logs-core.js";
import { stack } from "../chartmath.js";
import { enc } from "../api.js";
import { pageHeader } from "./common.js";

const SVG = "http://www.w3.org/2000/svg";
const MAX_ROWS = 24; // instances of one app on one computer with a row of their own
const GLIDE = { duration: 420, easing: "cubic-bezier(.2, .8, .2, 1)" };
const calm = matchMedia("(prefers-reduced-motion: reduce)");

/** The colour class of an instance. */
function podState(p) {
  const s = podStatus(p);
  if (s === "Terminating") return "term";
  if (["CrashLoopBackOff", "StartError", "Failed", "OOMKilled", "Unschedulable"].includes(s)) return "bad";
  if (s === "Running") return "ok";
  return "start";
}

/** The state to show for several instances at once: the worst of them. */
const worst = (pods) => ["bad", "start", "term"].find((s) => pods.some((p) => podState(p) === s)) || "ok";

const statusText = (p) => t(`status.pod.${podStatus(p)}`, {}, podStatus(p));

/** Instances worth drawing: running, starting, failing or stopping (not finished jobs). */
function livePods() {
  return state.pods.filter((p) => p.status.phase !== "Succeeded" &&
    !(p.status.phase === "Failed" && (p.metadata.ownerReferences || []).some((r) => r.kind === "Job")));
}

const r1 = (v) => Math.round(v * 10) / 10;
const names = (pods) => pods.map((p) => p.metadata.name);
const endpoints = (s) => (s.status.endpoints || []).map((e) => e.pod);
const selected = (s) => (Object.keys(s.spec.selector || {}).length ? names(servicePods(s)) : []);

export function render(root) {
  const svg = document.createElementNS(SVG, "svg");
  svg.setAttribute("class", "map-links");
  svg.setAttribute("aria-hidden", "true");
  const body = h("div", { class: "map-cols" });
  const field = h("div", { class: "map-field" }, svg, body);
  mount(root, pageHeader(t("nav.map"), t("map.subtitle")), h("div", { class: "map" }, field, legend()));

  const lines = new Map(); // "service→row" -> {path, from, to}: a line and the elements it connects
  const rows = new Map(); // instance -> the row that stands for it
  const places = new WeakMap(); // element -> its place at the last update, to glide from
  let moving = performance.now() + 1500; // until when something moves; at first the entrance does
  let frame = 0;
  let focus = null; // what the mouse or the keyboard is on: {svc: name} or {pods: names}

  function draw() {
    const pods = livePods();
    rows.clear();
    if (!state.nodes.length && !pods.length) {
      patch(body, emptyState("map", t("map.empty"), t("map.emptyHint")));
      arrange();
      return;
    }
    const fresh = [
      h("div", { class: "map-title" }, icon("globe", 13), t("map.entries")),
      h("div", { class: "map-title right" }, icon("server", 13), t("map.computers")),
      h("div", { class: "map-services" }, services()),
      h("div", { class: "map-computers" }, computers(pods)),
    ];
    fresh.forEach(light);
    patch(body, fresh);
    requestAnimationFrame(arrange);
  }

  // ---------------------------------------------------------- services

  function services() {
    if (!state.services.length) return h("div", { class: "map-svc none" }, icon("globe", 15), h("span", null, t("map.noServices")));
    return state.services.map((s, i) => {
      const name = s.metadata.name, n = endpoints(s).length;
      const routes = state.ingresses.flatMap((ing) => ing.spec.rules.flatMap((r) => r.paths
        .filter((p) => p.service === name).map((p) => ingressLabel(r.host, p.path))));
      return h("a", { class: `map-svc ${n ? "" : "down"}`, href: `#/services/${enc(name)}`, "data-svc": name, "data-key": name, style: { "--i": i, "--down": `var(--svc-${i})` }, ...points({ svc: name }) },
        h("span", { class: "map-icon" }, icon("globe", 15)),
        h("span", { class: "map-svc-text" },
          h("span", { class: "map-name" }, h("b", { class: "clip" }, name), h("span", { class: "faint mono small" }, s.spec.ports.map((p) => ":" + p.port).join(" "))),
          h("span", { class: "faint small" }, n ? t("map.backends", { n }) : t("map.noBackends")),
          routes.length ? h("span", { class: "map-routes" }, routes.map((r) => h("span", { class: "tag" }, icon("route", 10), h("span", { class: "clip" }, r)))) : null));
    });
  }

  // ---------------------------------------------------------- computers

  function computers(pods) {
    const all = [...new Set([...state.nodes.map((n) => n.metadata.name), ...pods.map((p) => p.spec.nodeName).filter(Boolean)])];
    // Apps stand in the order of their services, so that fewer lines cross.
    const place = new Map();
    state.services.forEach((s, i) => { for (const pod of selected(s)) if (!place.has(pod)) place.set(pod, i); });
    // Where each app runs, to warn about apps that live on one computer only.
    const homes = new Map();
    for (const p of pods) {
      const o = podOwner(p);
      if (!o || !p.spec.nodeName || podState(p) === "term") continue;
      const key = `${o.kind}/${o.name}`;
      homes.set(key, (homes.get(key) || new Set()).add(p.spec.nodeName));
    }
    const lonely = (a) => all.length > 1 && homes.get(a.key)?.size === 1 && a.owner.kind !== "DaemonSet";
    const waiting = pods.filter((p) => !p.spec.nodeName);
    return [
      ...all.map((name, i) => computer(name, i, apps(pods.filter((p) => p.spec.nodeName === name), place), lonely)),
      waiting.length ? h("div", { class: "map-node waiting", "data-key": "/waiting" },
        h("div", { class: "map-node-head" }, h("span", { class: "map-icon" }, icon("clock", 15)), h("b", null, t("map.waiting"))),
        list(apps(waiting, place), () => false)) : null,
    ];
  }

  function computer(name, i, apps, lonely) {
    const n = state.nodes.find((x) => x.metadata.name === name);
    const used = state.metrics.nodes?.[name];
    const has = n ? machine(n) : {};
    const down = n && n.status.state !== "Ready";
    const cpu = used ? share(parseCPU(used.cpu), parseCPU(has.cpu)) : null;
    // older agents only tell what the computer offers to apps, which is no measure for all of its memory
    const ram = used && n?.status.machine?.memory ? share(parseMem(used.memory), parseMem(has.memory)) : null;
    return h("div", { class: `map-node ${down ? "down" : ""} ${cpu > 95 ? "hot" : ""}`, "data-key": name, style: { "--i": i } },
      h("a", { class: "map-node-head", href: n ? `#/nodes/${enc(name)}` : null, ...points({ pods: apps.flatMap((a) => names(a.pods)) }) },
        h("span", { class: "map-icon" }, icon("server", 15)), h("b", { class: "clip" }, name),
        down ? pill(t("map.offline"), "bad") : null,
        used ? h("span", { class: "map-meters" },
          meter("CPU", cpu, `${Math.round(cpu)}%`, `${fmtCPU(parseCPU(used.cpu))} / ${fmtCPU(parseCPU(has.cpu))} CPU`),
          ram === null ? meter("RAM", null, fmtMem(parseMem(used.memory)), t("map.ramHint"))
            : meter("RAM", ram, `${Math.round(ram)}%`, `${fmtMem(parseMem(used.memory))} / ${fmtMem(parseMem(has.memory))}. ${t("map.ramHint")}`, "mem")) : null),
      apps.length ? list(apps, lonely) : h("div", { class: "map-idle" }, t("map.idle")));
  }

  const meter = (label, value, text, tip, tone) => h("span", { class: "map-meter", title: tip },
    h("span", { class: "faint" }, label), value === null ? null : loadBar(value, tone), h("span", { class: "map-meter-value" }, text));

  /** The apps of some instances: [{key, owner, pods, place}]. The place is that of the first service of the app. */
  function apps(pods, place) {
    const found = new Map();
    for (const p of pods) {
      const owner = podOwner(p) || { kind: "Pod", name: p.metadata.name };
      const key = `${owner.kind}/${owner.name}`;
      if (!found.has(key)) found.set(key, { key, owner, pods: [], place: Infinity });
      const a = found.get(key);
      a.pods.push(p);
      a.place = Math.min(a.place, place.get(p.metadata.name) ?? Infinity);
    }
    for (const a of found.values()) a.pods.sort((x, y) => x.metadata.name.localeCompare(y.metadata.name));
    return [...found.values()].sort((a, b) => a.place - b.place || a.owner.name.localeCompare(b.owner.name));
  }

  function list(apps, lonely) {
    const count = apps.reduce((n, a) => n + Math.min(a.pods.length, MAX_ROWS), 0);
    return h("div", { class: `map-apps ${count > 24 ? "tiny" : count > 12 ? "tight" : ""}` }, apps.map((a) => {
      const href = ownerHref(a.owner), many = a.pods.length > 1; // one instance shares the line with the name of its app
      const sum = many && usageOf(a.pods, parseCPU, parseMem);
      return h("div", { class: `map-app ${many ? "many" : ""}`, "data-key": a.key },
        h("div", { class: "map-app-head" },
          h(href ? "a" : "span", { class: "map-name", href, ...points({ pods: names(a.pods) }) }, avatar(a.owner.name), h("span", { class: "clip" }, a.owner.name)),
          lonely(a) ? h("span", { class: "map-only", title: t("map.onlyHere") }, icon("alert", 12)) : null,
          sum ? usage(sum) : null),
        instances(a, many, href));
    }));
  }

  /** The rows of an app's instances; of very many, the last healthy ones share a row. */
  function instances(a, many, href) {
    const healthyFirst = (x, y) => (podState(y) === "ok") - (podState(x) === "ok");
    const rest = a.pods.length > MAX_ROWS ? [...a.pods].reverse().sort(healthyFirst).slice(0, a.pods.length - MAX_ROWS + 1) : [];
    const more = `${a.key}@${a.pods[0].spec.nodeName}`;
    for (const p of a.pods) rows.set(p.metadata.name, rest.includes(p) ? more : p.metadata.name);
    return [
      ...a.pods.filter((p) => !rest.includes(p)).map((p, i) => {
        const name = p.metadata.name, look = podState(p);
        return h("a", { class: `map-pod ${look}`, href: `#/pods/${enc(name)}`, "data-row": name, "data-key": name, "aria-label": about(p), style: { "--n": i }, ...points({ pods: [name] }) },
          h("i", { class: `map-dot ${look}`, title: about(p) }), many ? h("span", { class: "map-id", title: about(p) }, shortName(name)) : null,
          look === "ok" ? usage(podUsage(name)) : h("span", { class: "map-state" }, statusText(p)));
      }),
      rest.length ? h("a", { class: "map-pod more", href, "data-row": more, "data-key": more, ...points({ pods: names(rest) }) },
        h("i", { class: `map-dot ${worst(rest)}` }), t("map.more", { n: rest.length })) : null,
    ];
  }

  const about = (p) => [p.metadata.name, statusText(p), p.status.restartCount ? t("map.restarts", { n: p.status.restartCount }) : ""].filter(Boolean).join(" · ");
  const usage = (u) => h("span", { class: "map-use" }, u ? [h("span", null, `${fmtCPU(parseCPU(u.cpu))} CPU`), h("span", null, fmtMem(parseMem(u.memory)))] : "—");

  // ---------------------------------------------------------- what belongs together

  /** The handlers of an element that shows what it is connected with. */
  function points(at) {
    const show = () => setFocus(at), leave = () => setFocus(null);
    return { onmouseenter: show, onmouseleave: leave, onfocus: show, onblur: leave };
  }

  function setFocus(f) {
    focus = f;
    light(body);
    lightLines();
  }

  const isLit = (svc, pods) => Boolean(focus) && (focus.svc ? focus.svc === svc : focus.pods.some((p) => pods.includes(p)));

  /** Marks the services and instances under el that belong to what is in focus, and dims the rest. */
  function light(el) {
    const services = state.services.filter((s) => isLit(s.metadata.name, selected(s)));
    const pods = focus?.pods || services.flatMap(selected);
    const lit = new Set(pods.map((p) => rows.get(p)));
    for (const x of el.querySelectorAll("[data-svc]")) x.classList.toggle("lit", services.some((s) => s.metadata.name === x.dataset.svc));
    for (const x of el.querySelectorAll("[data-row]")) x.classList.toggle("lit", lit.has(x.dataset.row));
    field.classList.toggle("focused", services.length > 0); // without a service there is no connection to show
  }

  // ---------------------------------------------------------- places and traffic lines

  /** How far down the map the layout puts the middle of an element. A movement on the way there does not count. */
  function middleOf(el) {
    let y = el.offsetHeight / 2;
    for (let e = el; e && e !== field; e = e.offsetParent) y += e.offsetTop + (e === el ? 0 : e.clientTop);
    return y;
  }

  /** Puts every service opposite its instances, as near as the others let it. */
  function placeServices(cards, dots) {
    if (!cards.size) return;
    const list = [...cards].map(([name, el]) => ({ name, el, y: middleOf(el), size: el.offsetHeight }));
    const column = list[0].el.parentElement, top = list[0].y - list[0].size / 2;
    let want = column.offsetHeight / 2;
    const tops = stack(list.map(({ name, size }) => {
      const own = state.services.filter((s) => s.metadata.name === name).flatMap(selected).map((p) => dots.get(rows.get(p))).filter(Boolean).map(middleOf);
      if (own.length) want = own.reduce((a, b) => a + b) / own.length - top;
      return { want, size };
    }), parseFloat(getComputedStyle(column).rowGap), Math.min(column.offsetHeight, innerHeight - 280)); // of a long list of computers only the beginning is on screen at first
    list.forEach(({ el, y, size }, i) => {
      const down = top + tops[i] + size / 2 - y;
      field.style.setProperty(`--svc-${i}`, `${down}px`);
      glide(el, y + down);
    });
  }

  /** Lets an element that has a new place move there from the last one. */
  function glide(el, y) {
    const by = (places.get(el) ?? y) - y;
    places.set(el, y);
    if (Math.abs(by) < 0.5 || calm.matches) return;
    el.animate({ translate: [`0 ${by}px`, "0 0"] }, { ...GLIDE, composite: "add" });
    moving = performance.now() + GLIDE.duration + 50;
  }

  /** After the page has changed: puts everything in its place and finds out which lines there are. */
  function arrange() {
    const cards = new Map([...body.querySelectorAll("[data-svc]")].map((el) => [el.dataset.svc, el]));
    const dots = new Map([...body.querySelectorAll("[data-row]")].map((el) => [el.dataset.row, el]));
    placeServices(cards, dots);
    for (const el of body.querySelectorAll(".map-node, .map-app, .map-pod")) glide(el, el.offsetTop); // each within the one around it
    const gone = new Set(lines.keys());
    for (const s of state.services) {
      for (const pod of endpoints(s)) {
        const id = `${s.metadata.name}→${rows.get(pod)}`, from = cards.get(s.metadata.name), to = dots.get(rows.get(pod));
        if (!from || !to) continue;
        if (!lines.has(id)) {
          const path = document.createElementNS(SVG, "path");
          path.setAttribute("class", "map-link");
          svg.appendChild(path);
          lines.set(id, { path });
        }
        Object.assign(lines.get(id), { from, to });
        gone.delete(id);
      }
    }
    for (const id of gone) {
      lines.get(id).path.remove();
      lines.delete(id);
    }
    lightLines();
    drawLines();
  }

  /** Draws the lines to where their ends are at the moment, again and again while something moves. */
  function drawLines() {
    const map = field.getBoundingClientRect();
    for (const line of lines.values()) {
      const a = line.from.getBoundingClientRect(), b = line.to.getBoundingClientRect();
      const x1 = a.right - map.left, x2 = b.left - map.left, w = x2 - x1;
      const y1 = a.top + a.height / 2 - map.top, y2 = b.top + b.height / 2 - map.top;
      const d = `M${r1(x1)},${r1(y1)} C${r1(x1 + w * 0.3)},${r1(y1)} ${r1(x2 - w * 0.6)},${r1(y2)} ${r1(x2)},${r1(y2)}`;
      if (line.d !== d) line.path.setAttribute("d", (line.d = d));
    }
    cancelAnimationFrame(frame);
    if (performance.now() < moving) frame = requestAnimationFrame(drawLines);
  }

  function lightLines() {
    for (const s of state.services) {
      for (const pod of endpoints(s)) lines.get(`${s.metadata.name}→${rows.get(pod)}`)?.path.classList.toggle("lit", isLit(s.metadata.name, [pod]));
    }
  }

  // The dashes flow towards the instances. Moving them redraws the whole
  // picture, so they move 30 times a second and not with every screen frame.
  const flow = setInterval(() => {
    if (lines.size && !document.hidden && !calm.matches) svg.style.strokeDashoffset = String(-((performance.now() / 100) % 12));
  }, 33);
  const resize = new ResizeObserver(arrange);
  resize.observe(field);
  draw();
  return { update: draw, destroy: () => { clearInterval(flow); cancelAnimationFrame(frame); resize.disconnect(); } };
}

function legend() {
  const item = (mark, key) => h("span", null, mark, t(key));
  const dot = (cls) => h("i", { class: `map-dot static ${cls}` });
  return h("div", { class: "map-legend" },
    item(dot("ok"), "map.legendOk"), item(dot("start"), "map.legendStart"), item(dot("bad"), "map.legendBad"), item(dot("term"), "map.legendTerm"),
    item(h("i", { class: "map-legend-line" }), "map.legendTraffic"),
    item(h("span", { class: "map-only" }, icon("alert", 12)), "map.legendOnly"));
}
