// Components shared by several pages.
import { h, mount, pill, age, button, toast, modal, dateTime } from "../dom.js";
import { t } from "../i18n.js";
import { appStatus, podStatus, podApp } from "../state.js";
import { enc } from "../api.js";

export function pageHeader(title, subtitle, ...actions) {
  return h("div", { class: "page-head" },
    h("div", null, h("h1", null, title), subtitle ? h("div", { class: "muted" }, subtitle) : null),
    h("div", { class: "row" }, actions));
}

export function breadcrumb(...items) {
  return h("div", { class: "crumbs" }, items.filter(Boolean).map((it, i) => [i ? h("span", { class: "sep" }, "/") : null, typeof it === "string" ? h("span", null, it) : it]));
}

const appCls = { healthy: "ok", updating: "info", degraded: "warn", stopped: "muted" };
export function appStatusPill(d) {
  const s = appStatus(d);
  return pill(t("status.app." + s), appCls[s]);
}

export function podStatusPill(p) {
  const s = podStatus(p);
  const cls = s === "Running" ? (p.status.ready ? "ok" : "warn")
    : ["CrashLoopBackOff", "Failed", "Unschedulable", "StartError"].includes(s) ? "bad"
    : s === "Succeeded" ? "info" : "warn";
  const label = t("status.pod." + s, {}, s);
  return pill(s === "Running" && !p.status.ready ? t("status.pod.Starting") : label, cls, p.status.message || undefined);
}

export function nodeStatusPill(n) {
  if (n.status.state !== "Ready") return pill(t("status.node.NotReady"), "bad");
  if (n.spec.unschedulable) return pill(t("status.node.Cordoned"), "warn");
  return pill(t("status.node.Ready"), "ok");
}

export function readyDots(ready, want) {
  return h("span", { class: "progress" }, Array.from({ length: Math.min(want, 12) }, (_, i) => h("span", { class: i < ready ? "on" : "" })));
}

/** Simple tabs. items: [[key, label, renderFn]] */
export function tabs(items, initial) {
  const body = h("div", { class: "tab-body" });
  const bar = h("div", { class: "tabs" });
  let active = initial || items[0][0];
  const show = (key) => {
    active = key;
    for (const b of bar.children) b.classList.toggle("active", b.dataset.key === key);
    const item = items.find((i) => i[0] === key);
    mount(body, item[2]());
  };
  for (const [key, label] of items) {
    bar.appendChild(h("button", { class: "tab", "data-key": key, onclick: () => show(key) }, label));
  }
  show(active);
  return { el: h("div", null, bar, body), refresh: () => show(active), active: () => active };
}

export function eventsTable(events, { showObject = true, compact = false } = {}) {
  if (!events.length) return h("div", { class: "empty small" }, t("events.none"));
  if (compact) {
    return h("div", { class: "event-list" }, events.slice().reverse().map((e) => h("div", { class: "event-item" },
      h("div", { class: "row" },
        h("b", { class: e.type === "Warning" ? "warn-text" : "" }, e.reason), e.count > 1 ? h("span", { class: "muted" }, `×${e.count}`) : null,
        h("span", { class: "spacer" }),
        h("span", { class: "muted small", title: dateTime(e.lastTimestamp) }, age(e.lastTimestamp))),
      h("div", { class: "small" }, objectLink(e.involvedObject.kind, e.involvedObject.name)),
      h("div", { class: "muted small wrap" }, e.message))));
  }
  return h("table", null,
    h("thead", null, h("tr", null, h("th", null, t("events.when")), h("th", null, t("events.type")), h("th", null, t("events.reason")),
      showObject ? h("th", null, t("events.object")) : null, h("th", null, t("events.message")))),
    h("tbody", null, events.slice().reverse().map((e) => h("tr", null,
      h("td", { class: "nowrap muted", title: dateTime(e.lastTimestamp) }, age(e.lastTimestamp)),
      h("td", null, e.type === "Warning" ? pill(t("events.warning"), "warn") : pill(t("events.normal"), "muted")),
      h("td", { class: "nowrap" }, h("b", null, e.reason), e.count > 1 ? h("span", { class: "muted" }, ` ×${e.count}`) : null),
      showObject ? h("td", { class: "mono nowrap" }, objectLink(e.involvedObject.kind, e.involvedObject.name)) : null,
      h("td", { class: "wrap message" }, e.message)))));
}
export function objectLink(kind, name) {
  const routes = { Deployment: "apps", Pod: "pods", Service: "services", Node: "nodes" };
  const r = routes[kind];
  const label = `${t("kind." + kind, {}, kind)}: ${name}`;
  return r ? h("a", { href: `#/${r}/${enc(name)}` }, label) : h("span", null, label);
}

export function podAppLink(p) {
  const app = podApp(p);
  return app ? h("a", { href: `#/apps/${enc(app)}` }, app) : h("span", { class: "muted" }, "—");
}

/** A live log viewer that streams a pod's output. Call stop() when done. */
export function logViewer(podName) {
  const pre = h("pre", { class: "logs" });
  const status = h("span", { class: "muted small" });
  let follow = true;
  let controller = null;
  let buffer = "";

  const render = () => {
    const atBottom = pre.scrollTop + pre.clientHeight >= pre.scrollHeight - 30;
    pre.textContent = buffer;
    if (follow && atBottom) pre.scrollTop = pre.scrollHeight;
  };
  async function connect() {
    controller?.abort();
    controller = new AbortController();
    buffer = "";
    render();
    status.textContent = t("logs.connecting");
    try {
      const res = await fetch(`/api/v1/pods/${enc(podName)}/log?follow=true&tail=1000`, { signal: controller.signal });
      if (!res.ok) {
        const body = await res.json().catch(() => ({}));
        status.textContent = "";
        buffer = body.message || res.statusText;
        render();
        return;
      }
      status.textContent = t("logs.streaming");
      const reader = res.body.getReader();
      const dec = new TextDecoder();
      for (;;) {
        const { done, value } = await reader.read();
        if (done) break;
        buffer += dec.decode(value, { stream: true });
        if (buffer.length > 2_000_000) buffer = buffer.slice(-1_000_000);
        render();
      }
      status.textContent = t("logs.ended");
    } catch (e) {
      if (e.name !== "AbortError") status.textContent = e.message;
    }
  }
  const followBox = h("label", { class: "check small" }, h("input", { type: "checkbox", checked: true, onchange: (e) => { follow = e.target.checked; } }), t("logs.follow"));
  const wrapBox = h("label", { class: "check small" }, h("input", { type: "checkbox", checked: true, onchange: (e) => pre.classList.toggle("nowrap", !e.target.checked) }), t("logs.wrap"));
  const download = button(t("logs.download"), () => {
    const a = h("a", { href: URL.createObjectURL(new Blob([buffer], { type: "text/plain" })), download: `${podName}.log` });
    a.click();
    URL.revokeObjectURL(a.href);
  }, "small");
  const el = h("div", { class: "log-viewer" },
    h("div", { class: "row log-tools" }, status, h("div", { class: "spacer" }), followBox, wrapBox, button(t("logs.reload"), connect, "small"), download),
    pre);
  connect();
  return { el, stop: () => controller?.abort() };
}

export function openLogs(podName) {
  const viewer = logViewer(podName);
  modal({ title: t("logs.title", { name: podName }), body: viewer.el, wide: true, onClose: viewer.stop });
}

export function errorBox(err) {
  if (!err) return null;
  const problems = String(err.message || err).replace(/^invalid object: /, "").split("; ");
  return h("div", { class: "alert bad" }, problems.length > 1 ? h("ul", null, problems.map((p) => h("li", null, p))) : problems[0]);
}

export function notify(msg) {
  toast(msg);
}
