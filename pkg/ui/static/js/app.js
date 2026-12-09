// Entry point: authentication gate, layout, router, palette.
import { get, post } from "./api.js";
import { h, mount, patch, toast, setPermit, avatar } from "./dom.js";
import { initMotion, applyTheme, originOf, transition } from "./motion.js";
import { icon, logo, shipLoader } from "./icons.js";
import { t, lang, setLang, languages } from "./i18n.js";
import { state, start, stop, subscribe, setProject, loadMe, can, canSomewhere, roleSummary, grantProjects } from "./state.js";
import { initPalette, showPalette } from "./palette.js";
import { renderAuth, renderJoin } from "./views/auth.js";
import * as access from "./views/access.js";
import * as clusterMap from "./views/map.js";
import * as overview from "./views/overview.js";
import * as apps from "./views/apps.js";
import * as appForm from "./views/appform.js";
import * as templates from "./views/templates.js";
import * as jobs from "./views/jobs.js";
import * as pods from "./views/pods.js";
import * as services from "./views/services.js";
import * as routesView from "./views/routes.js";
import * as config from "./views/config.js";
import * as nodes from "./views/nodes.js";
import * as eventsView from "./views/events.js";
import * as settings from "./views/settings.js";

const routes = [
  ["/", overview.render],
  ["/apps", apps.renderList],
  ["/apps/new", templates.render],
  ["/apps/new/blank", (r) => appForm.render(r, {})],
  ["/apps/new/:template", templates.renderTemplate],
  ["/apps/:name", apps.renderDetail],
  ["/apps/:name/edit", appForm.render],
  ["/daemonsets/:name", apps.renderDaemonSet],
  ["/daemonsets/:name/edit", (r, p) => appForm.render(r, { name: p.name, kind: "DaemonSet" })],
  ["/jobs", jobs.renderList],
  ["/jobs/new", (r) => jobs.renderForm(r, { kind: "Job" })],
  ["/jobs/:name", jobs.renderJob],
  ["/cronjobs/new", (r) => jobs.renderForm(r, { kind: "CronJob" })],
  ["/cronjobs/:name", jobs.renderCronJob],
  ["/cronjobs/:name/edit", (r, p) => jobs.renderForm(r, { kind: "CronJob", name: p.name })],
  ["/pods", pods.renderList],
  ["/pods/:name", pods.renderDetail],
  ["/services", services.renderList],
  ["/services/new", services.renderForm],
  ["/services/:name", services.renderDetail],
  ["/services/:name/edit", services.renderForm],
  ["/routes", routesView.renderList],
  ["/routes/new", routesView.renderForm],
  ["/routes/:name/edit", routesView.renderForm],
  ["/config", config.renderList],
  ["/config/new", config.renderForm],
  ["/config/:kind/:name", config.renderDetail],
  ["/nodes", nodes.renderList],
  ["/nodes/:name", nodes.renderDetail],
  ["/events", eventsView.render],
  ["/settings", settings.render],
  ["/access", access.render],
  ["/map", clusterMap.render],
];

const nav = [
  [null, [["/", "nav.overview", "home"]]],
  ["nav.workloads", [["/apps", "nav.apps", "apps"], ["/jobs", "nav.jobs", "clock"], ["/pods", "nav.pods", "layers"]]],
  ["nav.network", [["/services", "nav.services", "globe"], ["/routes", "nav.routes", "route"]]],
  ["nav.configuration", [["/config", "nav.config", "key"]]],
  ["nav.cluster", [["/map", "nav.map", "map"], ["/nodes", "nav.nodes", "server"], ["/events", "nav.events", "activity"]]],
  [null, [["/access", "nav.access", "shield"], ["/settings", "nav.settings", "settings"]]],
];

// What a role needs to see a page (pages not listed are open to everyone).
const navNeeds = {
  "/apps": ["deployments", "daemonsets"],
  "/jobs": ["jobs", "cronjobs"],
  "/pods": ["pods"],
  "/services": ["services"],
  "/routes": ["ingresses"],
  "/config": ["configmaps", "secrets"],
  "/nodes": ["nodes"],
  "/map": ["pods"],
  "/events": ["events"],
};
const navVisible = (href) => !navNeeds[href] || navNeeds[href].some((r) => canSomewhere("list", r));
setPermit(can);

function match(path) {
  for (const [pattern, view] of routes) {
    const pp = pattern.split("/");
    const parts = path.split("/");
    if (pp.length !== parts.length) continue;
    const params = {};
    let ok = true;
    for (let i = 0; i < pp.length; i++) {
      if (pp[i].startsWith(":")) {
        params[pp[i].slice(1)] = decodeURIComponent(parts[i]);
        if (parts[i] === "new") ok = false; // "/apps/new" is not an app called "new"
      } else if (pp[i] !== parts[i]) ok = false;
      if (!ok) break;
    }
    if (ok) return { view, params };
  }
  return null;
}

const root = document.getElementById("app");
let current = null;
let unsubscribe = null;

const currentPath = () => (location.hash.replace(/^#/, "") || "/").split("?")[0];

export function setTheme(theme, origin) {
  return applyTheme(theme, origin).then(syncThemeButton);
}
const toggleTheme = (e) => setTheme(document.documentElement.dataset.theme === "light" ? "dark" : "light", originOf(e));

// The theme button shows the theme it switches to; its icon spins in on change.
function themeIcon() {
  return icon(document.documentElement.dataset.theme === "light" ? "moon" : "sun", 17);
}
function syncThemeButton() {
  const btn = document.getElementById("theme-btn");
  if (btn) mount(btn, themeIcon());
}

// Language changes rebuild the whole dashboard; cross-fade between the two.
function switchLang(code) {
  return transition(() => { setLang(code); return boot(); });
}

function paletteActions() {
  return [
    can("create", "deployments") && { label: t("apps.new"), icon: "plus", run: () => { location.hash = "#/apps/new"; } },
    can("create", "cronjobs") && { label: t("jobs.newCron"), icon: "calendar", run: () => { location.hash = "#/cronjobs/new"; } },
    can("create", "configmaps") && { label: t("config.new"), icon: "key", run: () => { location.hash = "#/config/new"; } },
    can("create", "ingresses") && { label: t("routes.new"), icon: "route", run: () => { location.hash = "#/routes/new"; } },
    { label: t("nav.access"), icon: "shield", run: () => { location.hash = "#/access"; } },
    { label: t("palette.toggleTheme"), icon: "sun", run: toggleTheme },
    { label: t("palette.switchLang"), icon: "globe", run: () => switchLang(lang() === "uk" ? "en" : "uk") },
    { label: t("nav.logout"), icon: "logout", run: logout },
  ].filter(Boolean);
}

/** [name, color] of every project the user can pick. */
function projectChoices() {
  const out = state.projects.map((p) => [p.metadata.name, p.spec.color || "var(--accent)"]);
  for (const name of grantProjects()) if (!out.some(([n]) => n === name)) out.push([name, "var(--accent)"]);
  return out;
}

function projectSwitcher() {
  const wrap = h("div", { class: "menu-wrap" });
  const label = () => {
    const choice = projectChoices().find(([name]) => name === state.project);
    return [h("span", { class: "project-dot", style: { background: choice?.[1] || "var(--faint)" } }), h("span", null, choice ? choice[0] : t("projects.all"))];
  };
  const btn = h("button", { class: "btn small", onclick: (e) => { e.stopPropagation(); toggle(); } }, label(), icon("chevronDown", 14));
  let menu = null;
  const close = () => { menu?.remove(); menu = null; btn.classList.remove("open"); document.removeEventListener("click", close); };
  const toggle = () => {
    if (menu) return close();
    const item = (name, color, text) => h("button", { class: `menu-item ${state.project === name ? "active" : ""}`, onclick: () => { setProject(name); close(); mount(btn, label(), icon("chevronDown", 14)); } },
      h("span", { class: "project-dot", style: { background: color } }), text, state.project === name ? icon("check", 14) : null);
    menu = h("div", { class: "menu left" },
      item("", "var(--faint)", t("projects.all")),
      projectChoices().length ? h("div", { class: "menu-sep" }) : null,
      projectChoices().map(([name, color]) => item(name, color, name)),
      can("create", "projects", "") ? h("div", { class: "menu-sep" }) : null,
      can("create", "projects", "") ? h("button", { class: "menu-item", onclick: () => { close(); location.hash = "#/settings?projects"; } }, icon("folder", 14), t("projects.manage")) : null);
    wrap.appendChild(menu);
    btn.classList.add("open");
    setTimeout(() => document.addEventListener("click", close), 0);
  };
  wrap.appendChild(btn);
  return wrap;
}

/**
 * sailingLogo rocks the ship mark while the mouse is over the brand and,
 * when it leaves, lets the ship settle back from wherever it is instead of
 * snapping upright.
 */
function sailingLogo(brand) {
  const mark = brand.querySelector(".logo-mark");
  if (!mark?.animate) return brand;
  let anim = null;
  brand.addEventListener("mouseenter", () => {
    if (matchMedia("(prefers-reduced-motion: reduce)").matches) return;
    const from = getComputedStyle(mark).transform;
    anim?.cancel();
    anim = mark.animate([
      { transform: from === "none" ? "none" : from },
      { transform: "translateY(-3px) rotate(-5deg)", offset: 0.25 },
      { transform: "translateY(-1px) rotate(4deg)", offset: 0.75 },
      { transform: "none" },
    ], { duration: 1800, iterations: Infinity, easing: "ease-in-out" });
  });
  brand.addEventListener("mouseleave", () => {
    if (!anim) return;
    const from = getComputedStyle(mark).transform;
    anim.cancel();
    anim = mark.animate([
      { transform: from === "none" ? "none" : from },
      { transform: "translateY(0.5px) rotate(-1.5deg)", offset: 0.55 },
      { transform: "none" },
    ], { duration: 700, easing: "cubic-bezier(.2, .8, .2, 1)" });
  });
  return brand;
}

function layout() {
  const content = h("main", { class: "content", id: "content" });
  const sidebar = h("aside", { class: "sidebar" },
    sailingLogo(h("a", { class: "brand", href: "#/" }, logo(22), "flotilla", h("span", { class: "version" }, state.info.version ? "v" + state.info.version.replace(/-dev$/, "") : ""))),
    h("nav", { id: "nav" }),
    h("div", { class: "sidebar-foot" },
      state.me && !state.me.insecure ? h("a", { class: "me-chip", href: "#/access", title: t("access.myAccess") },
        avatar(state.me.name), h("span", { class: "me-text" }, h("b", null, state.me.name), h("span", { class: "faint small" }, roleSummary()))) : null,
      h("div", { class: "live", id: "live" }, h("span", { class: "dot" }), h("span", { id: "live-text" })),
      h("div", { class: "faint small" }, h("kbd", null, "Ctrl"), " ", h("kbd", null, "K"), " ", t("palette.hint"))));
  const top = h("header", { class: "topbar" },
    projectSwitcher(),
    h("button", { class: "search-btn", onclick: () => showPalette(paletteActions) }, icon("search", 15), h("span", null, t("palette.search")), h("kbd", null, "Ctrl K")),
    h("div", { class: "spacer" }),
    h("button", { class: "icon-btn theme-btn", id: "theme-btn", title: t("palette.toggleTheme"), onclick: toggleTheme }, themeIcon()),
    h("select", { class: "compact", "aria-label": t("settings.language"), onchange: (e) => switchLang(e.target.value) },
      languages.map(([code, l]) => h("option", { value: code, selected: code === lang() }, l))),
    h("button", { class: "icon-btn", title: t("nav.logout"), onclick: logout }, icon("logout", 17)));
  mount(root, h("div", { class: "shell" }, sidebar, h("div", { class: "main" }, top, content)));
  renderNav();
}

function renderNav() {
  const el = document.getElementById("nav");
  if (!el) return;
  const path = currentPath();
  const counts = {
    "/apps": state.deployments.length + state.daemonsets.length,
    "/jobs": state.cronjobs.length + state.jobs.filter((j) => !["Complete", "Failed"].includes(j.status.phase)).length,
    "/pods": state.pods.length,
    "/services": state.services.length,
    "/routes": state.ingresses.length,
    "/config": state.configmaps.length + state.secrets.length,
    "/nodes": state.nodes.length,
  };
  const problems = state.pods.filter((p) => ["CrashLoopBackOff", "Unschedulable", "StartError"].includes(p.status.reason)).length
    + state.nodes.filter((n) => n.status.state !== "Ready").length;
  patch(el, nav.filter(([, links]) => links.some(([href]) => navVisible(href))).map(([title, links]) => h("div", { class: "nav-section" },
    title ? h("div", { class: "nav-title" }, t(title)) : null,
    links.filter(([href]) => navVisible(href)).map(([href, key, ico]) => {
      const active = href === "/" ? path === "/" : path.startsWith(href) || (href === "/apps" && path.startsWith("/daemonsets")) || (href === "/jobs" && path.startsWith("/cronjobs"));
      const badge = href === "/" && problems ? h("span", { class: "badge bad" }, problems) : counts[href] ? h("span", { class: "badge" }, counts[href]) : null;
      return h("a", { href: "#" + href, class: `nav-link ${active ? "active" : ""}` }, icon(ico, 16), h("span", null, t(key)), badge);
    }))));
  const live = document.getElementById("live");
  if (live) {
    live.classList.toggle("on", state.connected);
    document.getElementById("live-text").textContent = state.connected ? t("common.live") : t("common.reconnecting");
  }
}

function route() {
  if (currentPath().startsWith("/join/")) return boot();
  const content = document.getElementById("content");
  if (!content) return;
  current?.destroy?.();
  current = null;
  const m = match(currentPath());
  window.scrollTo(0, 0);
  const page = h("div", { class: "page" });
  mount(content, page);
  if (!m) {
    mount(page, h("div", { class: "empty" }, shipLoader(), h("h3", null, t("common.notFound")), h("a", { href: "#/" }, t("nav.overview"))));
    return;
  }
  current = m.view(page, m.params) || {};
  renderNav();
}

async function logout() {
  await post("/api/auth/logout").catch(() => {});
  stop();
  boot();
}

function hideBoot() {
  const b = document.getElementById("boot");
  if (b) {
    b.classList.add("done");
    setTimeout(() => b.remove(), 400);
  }
}

async function boot() {
  document.documentElement.lang = lang();
  unsubscribe?.();
  current?.destroy?.();
  current = null;
  let status;
  try {
    status = await get("/api/auth/status");
  } catch (e) {
    hideBoot();
    mount(root, h("div", { class: "auth" }, h("div", { class: "auth-card" }, shipLoader(t("common.serverUnreachable")), h("p", { class: "muted" }, e.message))));
    setTimeout(boot, 3000);
    return;
  }
  const path = currentPath();
  if (status.configured && path.startsWith("/join/")) {
    stop();
    hideBoot();
    renderJoin(root, decodeURIComponent(path.slice("/join/".length)), boot);
    return;
  }
  if (!status.configured || !status.authenticated) {
    stop();
    hideBoot();
    renderAuth(root, status, boot);
    return;
  }
  await loadMe();
  if (!state.loaded) await start();
  hideBoot();
  layout();
  unsubscribe = subscribe(() => {
    renderNav();
    current?.update?.();
  });
  route();
}

window.addEventListener("hashchange", route);
// settings page asks for these without importing the app shell
window.addEventListener("flotilla:theme", (e) => setTheme(e.detail.theme, e.detail.origin));
window.addEventListener("flotilla:lang", (e) => switchLang(e.detail.lang));
window.addEventListener("flotilla:unauthorized", () => {
  toast(t("auth.sessionExpired"), "bad");
  stop();
  boot();
});
initPalette(paletteActions);
initMotion(root);
boot();
