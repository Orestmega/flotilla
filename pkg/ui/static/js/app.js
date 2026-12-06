// Entry point: authentication gate, layout and hash router.
import { get, post } from "./api.js";
import { h, mount, toast } from "./dom.js";
import { t, lang, setLang, languages } from "./i18n.js";
import { state, start, stop, subscribe } from "./state.js";
import { renderAuth } from "./views/auth.js";
import * as overview from "./views/overview.js";
import * as apps from "./views/apps.js";
import * as appForm from "./views/appform.js";
import * as pods from "./views/pods.js";
import * as services from "./views/services.js";
import * as nodes from "./views/nodes.js";
import * as eventsView from "./views/events.js";
import * as settings from "./views/settings.js";

const routes = [
  ["/", overview.render],
  ["/apps", apps.renderList],
  ["/apps/new", appForm.render],
  ["/apps/:name", apps.renderDetail],
  ["/apps/:name/edit", appForm.render],
  ["/pods", pods.renderList],
  ["/pods/:name", pods.renderDetail],
  ["/services", services.renderList],
  ["/services/new", services.renderForm],
  ["/services/:name", services.renderDetail],
  ["/services/:name/edit", services.renderForm],
  ["/nodes", nodes.renderList],
  ["/nodes/:name", nodes.renderDetail],
  ["/events", eventsView.render],
  ["/settings", settings.render],
];

const nav = [
  ["/", "nav.overview", "◎"],
  ["/apps", "nav.apps", "▣"],
  ["/pods", "nav.pods", "◫"],
  ["/services", "nav.services", "⇄"],
  ["/nodes", "nav.nodes", "▤"],
  ["/events", "nav.events", "≡"],
  ["/settings", "nav.settings", "⚙"],
];

function match(path) {
  for (const [pattern, view] of routes) {
    const pp = pattern.split("/");
    const parts = path.split("/");
    if (pp.length !== parts.length) continue;
    const params = {};
    let ok = true;
    for (let i = 0; i < pp.length; i++) {
      if (pp[i].startsWith(":")) params[pp[i].slice(1)] = decodeURIComponent(parts[i]);
      else if (pp[i] !== parts[i]) { ok = false; break; }
    }
    // "/apps/new" must not be treated as an app called "new"
    if (ok && params.name === "new" && pattern.includes(":name")) ok = false;
    if (ok) return { view, params };
  }
  return null;
}

const root = document.getElementById("app");
let current = null;
let unsubscribe = null;

function currentPath() {
  const p = location.hash.replace(/^#/, "") || "/";
  return p.split("?")[0];
}

function layout() {
  const content = h("main", { class: "content", id: "content" });
  const sidebar = h("aside", { class: "sidebar" },
    h("a", { class: "brand", href: "#/" }, h("span", { class: "logo" }, "⛵"), "flotilla"),
    h("nav", { id: "nav" }),
    h("div", { class: "sidebar-foot" },
      h("div", { class: "live", id: "live" }, h("span", { class: "dot" }), h("span", { id: "live-text" })),
      h("div", { class: "muted small" }, state.info.version ? "v" + state.info.version : "")));
  const top = h("header", { class: "topbar" },
    h("div", { class: "spacer" }),
    h("select", { class: "lang", "aria-label": t("settings.language"), onchange: (e) => { setLang(e.target.value); boot(); } },
      languages.map(([code, label]) => h("option", { value: code, selected: code === lang() }, label))),
    h("button", { class: "btn small", onclick: logout }, t("nav.logout")));
  mount(root, h("div", { class: "shell" }, sidebar, h("div", { class: "main" }, top, content)));
  renderNav();
}

function renderNav() {
  const el = document.getElementById("nav");
  if (!el) return;
  const path = currentPath();
  const counts = {
    "/apps": state.deployments.length,
    "/pods": state.pods.length,
    "/services": state.services.length,
    "/nodes": state.nodes.length,
  };
  const problems = state.pods.filter((p) => ["CrashLoopBackOff", "Unschedulable", "Failed"].includes(p.status.reason || p.status.phase)).length
    + state.nodes.filter((n) => n.status.state !== "Ready").length;
  mount(el, nav.map(([href, key, icon]) => {
    const active = href === "/" ? path === "/" : path.startsWith(href);
    const badge = href === "/" && problems ? h("span", { class: "badge bad" }, problems) : counts[href] !== undefined ? h("span", { class: "badge" }, counts[href]) : null;
    return h("a", { href: "#" + href, class: active ? "active" : "" }, h("span", { class: "icon" }, icon), h("span", null, t(key)), badge);
  }));
  const live = document.getElementById("live");
  if (live) {
    live.classList.toggle("on", state.connected);
    document.getElementById("live-text").textContent = state.connected ? t("common.live") : t("common.reconnecting");
  }
}

function route() {
  const content = document.getElementById("content");
  if (!content) return;
  current?.destroy?.();
  current = null;
  const m = match(currentPath());
  window.scrollTo(0, 0);
  if (!m) {
    mount(content, h("div", { class: "empty" }, h("h2", null, t("common.notFound")), h("a", { href: "#/" }, t("nav.overview"))));
    return;
  }
  current = m.view(content, m.params) || {};
  renderNav();
}

async function logout() {
  await post("/api/auth/logout").catch(() => {});
  stop();
  boot();
}

async function boot() {
  document.documentElement.lang = lang();
  document.title = "flotilla";
  unsubscribe?.();
  current?.destroy?.();
  current = null;
  let status;
  try {
    status = await get("/api/auth/status");
  } catch (e) {
    mount(root, h("div", { class: "empty" }, h("h2", null, t("common.serverUnreachable")), h("p", null, e.message)));
    setTimeout(boot, 3000);
    return;
  }
  if (!status.configured || !status.authenticated) {
    stop();
    renderAuth(root, status, boot);
    return;
  }
  if (!state.loaded) await start();
  layout();
  unsubscribe = subscribe(() => {
    renderNav();
    current?.update?.();
  });
  route();
}

window.addEventListener("hashchange", route);
window.addEventListener("flotilla:unauthorized", () => {
  toast(t("auth.sessionExpired"), "bad");
  stop();
  boot();
});

boot();
