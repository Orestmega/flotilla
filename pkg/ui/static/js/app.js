// Entry point: authentication gate, layout, router, palette.
import { get, post } from "./api.js";
import { h, mount, patch, toast, setPermit, avatar, emptyState } from "./dom.js";
import { takeOff, initMotion, applyTheme, originOf, transition, beat } from "./motion.js";
import { icon, logo, shipLoader } from "./icons.js";
import { t, lang, setLang, languages } from "./i18n.js";
import {
  state, start, stop, subscribe, setProject, loadMe, can, canSomewhere, roleSummary, grantProjects, problems, reconnectNow, onReconnect,
} from "./state.js";
import { initPalette, showPalette } from "./palette.js";
import { initTooltips } from "./tooltip.js";
import { dropdown } from "./menu.js";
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

/** What the command palette offers besides the objects of the cluster. */
function paletteEntries() {
  if (!document.getElementById("content")) return null; // not signed in
  return { pages: palettePages(), actions: paletteActions() };
}

const palettePages = () => nav.flatMap(([, links]) => links).filter(([href]) => navVisible(href))
  .map(([href, key, ico]) => ({ label: t(key), icon: ico, run: () => { location.hash = `#${href}`; } }));

function paletteActions() {
  return [
    can("create", "deployments") && { label: t("apps.new"), icon: "plus", run: () => { location.hash = "#/apps/new"; } },
    can("create", "cronjobs") && { label: t("jobs.newCron"), icon: "calendar", run: () => { location.hash = "#/cronjobs/new"; } },
    can("create", "configmaps") && { label: t("config.new"), icon: "key", run: () => { location.hash = "#/config/new"; } },
    can("create", "ingresses") && { label: t("routes.new"), icon: "route", run: () => { location.hash = "#/routes/new"; } },
    can("create", "services") && { label: t("services.newTitle"), icon: "globe", run: () => { location.hash = "#/services/new"; } },
    { label: t("palette.toggleTheme"), icon: "sun", run: () => toggleTheme() },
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
  const dot = (color) => h("span", { class: "project-dot", style: { background: color } });
  const pick = (name, color, label) => ({ label, lead: dot(color), active: state.project === name, run: () => setProject(name) });
  return dropdown(h("button", { class: "btn small", id: "project-btn", type: "button" }), () => {
    const projects = projectChoices();
    return [
      pick("", "var(--faint)", t("projects.all")),
      ...(projects.length ? [null, ...projects.map(([name, color]) => pick(name, color, name))] : []),
      ...(can("create", "projects", "") ? [null, { label: t("projects.manage"), lead: icon("folder", 14), run: () => { location.hash = "#/settings?projects"; } }] : []),
    ];
  }, { align: "left" });
}

function renderProject() {
  const btn = document.getElementById("project-btn");
  if (!btn) return;
  const choice = projectChoices().find(([name]) => name === state.project);
  patch(btn, h("span", { class: "project-dot", style: { background: choice?.[1] || "var(--faint)" } }), h("span", { class: "clip" }, choice ? choice[0] : t("projects.all")), icon("chevronDown", 14));
}

function langMenu() {
  return dropdown(h("button", { class: "icon-btn lang-btn", type: "button", "aria-label": t("settings.language") }, icon("globe", 17), h("span", null, lang() === "uk" ? "УКР" : "ENG")),
    () => languages.map(([code, label]) => ({ label, active: code === lang(), run: () => { if (code !== lang()) switchLang(code); } })));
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
  const content = h("main", { class: "content", id: "content", tabindex: "-1" });
  const sidebar = h("aside", { class: "sidebar" },
    sailingLogo(h("a", { class: "brand", href: "#/" }, logo(22), "flotilla", h("span", { class: "version" }, state.info.version ? "v" + state.info.version.replace(/-dev$/, "") : ""))),
    h("nav", { id: "nav", class: "nav", "aria-label": t("ui.pages") }),
    h("div", { class: "sidebar-foot" },
      state.me && !state.me.insecure ? h("a", { class: "me-chip", href: "#/access", title: t("access.myAccess") },
        avatar(state.me.name), h("span", { class: "me-text" }, h("b", null, state.me.name), h("span", { class: "faint small" }, roleSummary()))) : null,
      h("div", { class: "live", id: "live" }, h("span", { class: "dot" }), h("span", { id: "live-text" }))));
  const top = h("header", { class: "topbar" },
    projectSwitcher(),
    h("button", { class: "search-btn", type: "button", onclick: () => showPalette(paletteEntries) }, icon("search", 15), h("span", null, t("palette.search")), h("kbd", null, "Ctrl K")),
    h("div", { class: "spacer" }),
    langMenu(),
    h("button", { class: "icon-btn theme-btn", id: "theme-btn", type: "button", title: t("palette.toggleTheme"), onclick: toggleTheme }, themeIcon()),
    state.me?.insecure ? null : h("button", { class: "icon-btn", type: "button", title: t("nav.logout"), onclick: logout }, icon("logout", 17)));
  mount(root, h("div", { class: "shell" }, sidebar, h("div", { class: "main" }, top, h("div", { id: "offline" }), content)));
  renderShell();
}

/** Everything around the page that follows the live state. */
function renderShell() {
  renderNav();
  renderProject();
  renderOffline();
  renderTitle();
}

const inSection = (href, path) => (href === "/" ? path === "/" : path === href || path.startsWith(`${href}/`)
  || (href === "/apps" && path.startsWith("/daemonsets")) || (href === "/jobs" && path.startsWith("/cronjobs")));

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
  const wrong = problems().length;
  patch(el, nav.filter(([, links]) => links.some(([href]) => navVisible(href))).map(([title, links]) => h("div", { class: "nav-section" },
    title ? h("div", { class: "nav-title" }, t(title)) : null,
    links.filter(([href]) => navVisible(href)).map(([href, key, ico]) => {
      const active = inSection(href, path);
      const badge = href === "/" && wrong ? h("span", { class: "badge bad" }, wrong) : counts[href] ? h("span", { class: "badge" }, counts[href]) : null;
      return h("a", { href: "#" + href, class: `nav-link ${active ? "active" : ""}`, "aria-current": active ? "page" : undefined }, icon(ico, 16), h("span", null, t(key)), badge);
    }))));
  const live = document.getElementById("live");
  if (live) {
    live.classList.toggle("on", state.connected);
    document.getElementById("live-text").textContent = state.connected ? t("common.live") : t("common.reconnecting");
  }
}

// The dot next to "live" beats whenever something new arrives.
let lastBeat = 0;
function heartbeat() {
  if (!state.connected || performance.now() - lastBeat < 1500) return;
  lastBeat = performance.now();
  beat(document.querySelector("#live .dot"));
}

// A short hiccup is nobody's business; after a moment say that what is on
// screen may be out of date.
const OFFLINE_AFTER = 2500;
let offlineTimer = null;
function renderOffline() {
  const el = document.getElementById("offline");
  if (!el) return;
  clearTimeout(offlineTimer);
  const down = !state.connected && state.offlineSince > 0;
  const wait = state.offlineSince + OFFLINE_AFTER - Date.now();
  if (down && wait > 0) offlineTimer = setTimeout(renderOffline, wait + 20);
  patch(el, down && wait <= 0 ? h("div", { class: "offline", role: "status" }, icon("alert", 15), h("span", null, t("ui.offline")),
    h("button", { class: "btn small", type: "button", onclick: reconnectNow }, t("ui.retryNow"))) : null);
}

// The browser tab says which page this is and how many problems there are, so
// that a dashboard in a background tab is useful too.
let pageName = "";
function renderTitle() {
  const wrong = problems().length;
  document.title = `${wrong ? `(${wrong}) ` : ""}${pageName ? `${pageName} · ` : ""}flotilla`;
}

function nameOf(path, params) {
  if (params.name) return params.name;
  const link = nav.flatMap(([, links]) => links).find(([href]) => inSection(href, path));
  return link ? t(link[1]) : "";
}

// "Back" returns to where the previous page was scrolled to.
const scrolls = new Map();
let entryKey = null;
history.scrollRestoration = "manual";

function route() {
  if (currentPath().startsWith("/join/")) return boot();
  const content = document.getElementById("content");
  if (!content) return undefined;
  if (entryKey) scrolls.set(entryKey, window.scrollY);
  entryKey = window.navigation?.currentEntry?.key ?? null;
  current?.destroy?.();
  current = null;
  const path = currentPath();
  const m = match(path);
  const page = h("div", { class: "page" });
  const land = takeOff(content.firstElementChild);
  mount(content, page);
  pageName = m ? nameOf(path, m.params) : "";
  if (!m) {
    mount(page, h("div", { class: "empty" }, shipLoader(), h("h3", null, t("common.notFound")), h("a", { class: "btn", href: "#/" }, icon("home", 15), t("nav.overview"))));
  } else {
    try {
      current = m.view(page, m.params) || {};
    } catch (e) {
      console.error(e);
      mount(page, emptyState("alert", t("ui.pageBroken"), e.message, h("button", { class: "btn", type: "button", onclick: () => location.reload() }, icon("refresh", 15), t("ui.reload"))));
    }
  }
  window.scrollTo(0, (entryKey && scrolls.get(entryKey)) || 0);
  land(page);
  (page.querySelector("[autofocus]") || content).focus({ preventScroll: true }); // the keyboard continues from the new page
  renderShell();
  return undefined;
}

// flotilla may have been upgraded while this page was open: it would then run
// old scripts against a new server.
const dashboardTag = () => fetch("/", { method: "HEAD", cache: "no-store" }).then((res) => (res.ok ? res.headers.get("ETag") : null), () => null);
let loadedTag = null;
async function checkVersion() {
  const tag = await dashboardTag();
  if (!tag || !loadedTag || tag === loadedTag) return;
  loadedTag = tag; // say it once
  toast(t("ui.newVersion"), "info", { timeout: 0, action: { label: t("ui.reload"), run: () => location.reload() } });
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
    mount(root, h("div", { class: "auth" }, h("div", { class: "auth-card" }, shipLoader(t("common.serverUnreachable")), h("p", { class: "muted" }, e.status ? e.message : t("common.retryHint")))));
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
  const show = () => {
    layout();
    unsubscribe = subscribe(() => {
      if (document.hidden) { renderTitle(); return; } // the rest is drawn when somebody looks
      renderShell();
      heartbeat();
      current?.update?.();
    });
    route();
  };
  if (root.querySelector(".auth")) await transition(show); // the sign-in page fades into the dashboard
  else show();
}

window.addEventListener("hashchange", route);
document.addEventListener("visibilitychange", () => {
  if (document.hidden || !document.getElementById("content") || !state.loaded) return;
  renderShell();
  current?.update?.();
});
// settings page asks for these without importing the app shell
window.addEventListener("flotilla:theme", (e) => setTheme(e.detail.theme, e.detail.origin));
window.addEventListener("flotilla:lang", (e) => switchLang(e.detail.lang));
window.addEventListener("flotilla:unauthorized", () => {
  toast(t("auth.sessionExpired"), "bad");
  stop();
  boot();
});
onReconnect(checkVersion);
dashboardTag().then((tag) => { loadedTag = tag; });
initPalette(paletteEntries);
initTooltips();
initMotion(root);
boot();
