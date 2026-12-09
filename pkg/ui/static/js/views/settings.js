// Settings: appearance, notifications, projects, access.
import { get, post, put, del, enc } from "../api.js";
import { h, mount, patch, busy, toast, confirmDialog, copyBox, infoGrid, iconButton, age, pill, emptyState, allow } from "../dom.js";
import { icon } from "../icons.js";
import { t, lang, languages } from "../i18n.js";
import { state } from "../state.js";
import { pageHeader, errorBox, tabs } from "./common.js";

const EVENTS = ["crash", "nodeDown", "deploy", "job", "scale"];
const CHANNEL_ICONS = { telegram: "send", discord: "bell", slack: "bell", webhook: "globe" };
// The add forms survive live re-renders (so half-typed input is never lost)
// and are only rebuilt empty after a successful save.
let forms = {};
let redraw = () => {};
function kept(key, make) {
  if (!forms[key]) {
    forms[key] = make(() => { forms[key] = null; redraw(); });
    forms[key]._keep = true;
  }
  return forms[key];
}

const COLORS = ["#3b82f6", "#22c55e", "#f59e0b", "#ef4444", "#a855f7", "#06b6d4", "#ec4899", "#64748b"];

export function render(root) {
  const initial = location.hash.includes("?projects") ? "projects" : location.hash.includes("?notify") ? "notify" : "general";
  let active = initial;
  const body = h("div");
  forms = {};
  redraw = () => draw();
  mount(root, pageHeader(t("nav.settings"), t("settings.subtitle")), body);
  function draw() {
    const tb = tabs([
      ["general", t("settings.general"), generalTab, "settings"],
      allow("list", "notificationchannels", "") && ["notify", t("notify.title"), notifyTab, "bell"],
      allow("list", "projects", "") && ["projects", t("projects.title"), projectsTab, "folder"],
      allow("get", "clustertoken", "") && ["access", t("settings.connect"), accessTab, "server"],
    ].filter(Boolean), active, (k) => { active = k; draw(); });
    patch(body, tb);
  }
  draw();
  // re-render live lists, but never while the user is typing in a form
  return { update: () => { if (["notify", "projects"].includes(active)) draw(); } };
}

// ------------------------------------------------------------ general

function generalTab() {
  const theme = document.documentElement.dataset.theme;
  const setTheme = (v, e) => {
    const r = e.currentTarget.getBoundingClientRect();
    window.dispatchEvent(new CustomEvent("flotilla:theme", { detail: { theme: v, origin: { x: r.left + r.width / 2, y: r.top + r.height / 2 } } }));
    setTimeout(redraw, 0);
  };
  const i = state.info;
  return h("div", { class: "grid-2" },
    h("div", null,
      h("div", { class: "card" }, h("h3", null, icon("sun", 15), t("settings.theme")),
        h("div", { class: "segmented" },
          h("button", { class: theme === "dark" ? "active" : "", onclick: (e) => setTheme("dark", e) }, icon("moon", 14), t("settings.dark")),
          h("button", { class: theme === "light" ? "active" : "", onclick: (e) => setTheme("light", e) }, icon("sun", 14), t("settings.light")))),
      h("div", { class: "card" }, h("h3", null, icon("globe", 15), t("settings.language")),
        h("div", { class: "segmented" }, languages.map(([code, label]) =>
          h("button", { class: code === lang() ? "active" : "", onclick: () => window.dispatchEvent(new CustomEvent("flotilla:lang", { detail: { lang: code } })) }, label))))),
    h("div", { class: "card" }, h("h3", null, icon("sparkles", 15), t("settings.about")), infoGrid([
      [t("settings.version"), `${i.version || "?"} (${i.commit || "?"})`],
      [t("settings.system"), `${i.os}/${i.arch}`],
      [t("settings.dataDir"), h("code", null, i.dataDir || "—")],
      [t("settings.gateway"), i.ingress ? h("code", null, i.ingress) : t("settings.gatewayOff")],
      [t("settings.cli"), h("code", null, "flotilla get pods")],
    ]), h("p", { class: "hint", style: { marginTop: "12px" } }, t("settings.cliHint"))));
}

// ------------------------------------------------------------ notifications

function notifyTab() {
  const list = h("div");
  const form = allow("create", "notificationchannels", "") ? kept("channel", channelForm) : null;
  const channels = state.all.notificationchannels;
  mount(list, channels.length ? h("div", { class: "cards" }, channels.map((c) => h("div", { class: "card" },
    h("div", { class: "card-head" },
      h("h3", null, icon(CHANNEL_ICONS[c.spec.type] || "bell", 15), c.metadata.name, h("span", { class: "tag" }, c.spec.type)),
      c.spec.disabled ? pill(t("notify.off"), "muted") : c.status.lastError ? pill(t("notify.error"), "bad") : pill(t("notify.on"), "ok")),
    h("div", { class: "row small", style: { marginBottom: "10px" } }, (c.spec.events || []).map((e) => h("span", { class: "tag" }, t("notify.ev." + e)))),
    c.status.lastError ? h("div", { class: "alert bad small" }, c.status.lastError) : null,
    h("div", { class: "faint small" }, c.status.lastSent ? t("notify.lastSent", { age: age(c.status.lastSent) }) : t("notify.neverSent")),
    !allow("update", "notificationchannels", "") ? null : h("div", { class: "row", style: { marginTop: "12px" } },
      iconButton("send", t("notify.test"), (e) => busy(e.currentTarget, async () => {
        await post(`/api/v1/notificationchannels/${enc(c.metadata.name)}/test`);
        toast(t("notify.testSent"));
      }), "small"),
      iconButton(c.spec.disabled ? "play" : "pause", c.spec.disabled ? t("notify.enable") : t("notify.disable"), (e) => busy(e.currentTarget, async () => {
        const cur = await get(`/api/v1/notificationchannels/${enc(c.metadata.name)}`);
        cur.spec.disabled = !cur.spec.disabled;
        delete cur.metadata.resourceVersion;
        await put(`/api/v1/notificationchannels/${enc(c.metadata.name)}`, cur);
      }), "small"),
      iconButton("trash", "", async () => {
        if (!await confirmDialog({ title: t("notify.delete"), message: t("notify.deleteConfirm", { name: c.metadata.name }), confirmLabel: t("common.delete"), danger: true })) return;
        await del(`/api/v1/notificationchannels/${enc(c.metadata.name)}`);
      }, "small danger icon-only"))))) : emptyState("bell", t("notify.empty"), t("notify.emptyHint")));
  return h("div", null, list, form);
}

function channelForm(done) {
  const m = { name: "", type: "telegram", token: "", chat: "", url: "", events: [...EVENTS] };
  const errors = h("div");
  const fields = h("div");
  const fld = (label, el, hint) => h("label", { class: "field" }, h("span", { class: "field-label" }, label), el, hint ? h("span", { class: "hint" }, hint) : null);
  const typeSeg = h("div", { class: "segmented" });
  const drawType = () => {
    mount(typeSeg, ["telegram", "discord", "slack", "webhook"].map((v) => h("button", { type: "button", class: m.type === v ? "active" : "", onclick: () => { m.type = v; drawType(); } }, icon(CHANNEL_ICONS[v], 14), t("notify.type." + v))));
    mount(fields, m.type === "telegram"
      ? h("div", { class: "grid-2" },
        fld(t("notify.botToken"), h("input", { type: "password", autocomplete: "new-password", "data-1p-ignore": "", "data-lpignore": "true", value: m.token, oninput: (e) => { m.token = e.target.value; } }), t("notify.botTokenHint")),
        fld(t("notify.chatId"), h("input", { class: "mono", autocomplete: "off", value: m.chat, oninput: (e) => { m.chat = e.target.value; } }), t("notify.chatIdHint")))
      : fld(t("notify.url"), h("input", { class: "mono", value: m.url, placeholder: "https://…", oninput: (e) => { m.url = e.target.value; } }), t("notify.urlHint." + m.type)));
  };
  drawType();
  const submit = h("button", { class: "btn primary", type: "submit" }, icon("plus", 15), t("notify.add"));
  return h("form", {
    class: "card form",
    onsubmit: async (e) => {
      e.preventDefault();
      mount(errors);
      const spec = { type: m.type, events: m.events };
      if (m.type === "telegram") Object.assign(spec, { telegramToken: m.token.trim(), telegramChatID: m.chat.trim() });
      else spec.url = m.url.trim();
      submit.disabled = true;
      try {
        await post("/api/v1/notificationchannels", { apiVersion: "flotilla/v1", kind: "NotificationChannel", metadata: { name: m.name.trim() }, spec });
        await post(`/api/v1/notificationchannels/${enc(m.name.trim())}/test`).then(() => toast(t("notify.testSent"))).catch((err) => toast(err.message, "bad"));
        done();
      } catch (err) {
        mount(errors, errorBox(err));
      } finally {
        submit.disabled = false;
      }
    },
  },
    h("h3", null, icon("plus", 15), t("notify.new")),
    fld(t("notify.name"), h("input", { class: "mono", autocomplete: "off", required: true, placeholder: "my-telegram", oninput: (e) => { m.name = e.target.value; } })),
    fld(t("notify.where"), typeSeg),
    fields,
    fld(t("notify.events"), h("div", { class: "row" }, EVENTS.map((ev) => h("label", { class: "check", style: { marginRight: "12px" } },
      h("input", { type: "checkbox", checked: true, onchange: (e) => { m.events = e.target.checked ? [...m.events, ev] : m.events.filter((x) => x !== ev); } }), t("notify.ev." + ev))))),
    errors,
    h("div", { class: "row" }, submit, h("span", { class: "hint" }, t("notify.addHint"))));
}

// ------------------------------------------------------------ projects

function projectsTab() {
  const projects = state.all.projects;
  const count = (p) => ["deployments", "daemonsets", "cronjobs", "services"].reduce((a, r) => a + state.all[r].filter((o) => o.metadata.labels?.["flotilla.io/project"] === p).length, 0);
  return h("div", null,
    h("p", { class: "muted" }, t("projects.hint")),
    projects.length ? h("div", { class: "table-wrap", style: { marginBottom: "16px" } }, h("table", null, h("tbody", null, projects.map((p) => h("tr", null,
      h("td", null, h("div", { class: "name-cell" }, h("span", { class: "project-dot", style: { background: p.spec.color || "var(--accent)", width: "12px", height: "12px" } }), h("b", null, p.metadata.name))),
      h("td", { class: "muted" }, p.spec.description || ""),
      h("td", { class: "faint" }, t("projects.items", { n: count(p.metadata.name) })),
      h("td", { class: "right" }, !allow("delete", "projects", "") ? null : iconButton("trash", "", async () => {
        if (!await confirmDialog({ title: t("projects.delete"), message: t("projects.deleteConfirm", { name: p.metadata.name }), confirmLabel: t("common.delete"), danger: true })) return;
        await del(`/api/v1/projects/${enc(p.metadata.name)}`);
      }, "small danger icon-only"))))))) : null,
    allow("create", "projects", "") ? kept("project", projectForm) : null);
}

function projectForm(done) {
  const m = { name: "", description: "", color: COLORS[0] };
  const errors = h("div");
  const colorsEl = h("div", { class: "row" });
  const drawColors = () => mount(colorsEl, COLORS.map((c) => h("button", { type: "button", class: "icon-btn", style: { outline: m.color === c ? "2px solid var(--text)" : "none" }, onclick: () => { m.color = c; drawColors(); } }, h("span", { class: "project-dot", style: { background: c, width: "16px", height: "16px" } }))));
  drawColors();
  return h("form", {
    class: "card form",
    onsubmit: async (e) => {
      e.preventDefault();
      mount(errors);
      try {
        await post("/api/v1/projects", { apiVersion: "flotilla/v1", kind: "Project", metadata: { name: m.name.trim() }, spec: { description: m.description, color: m.color } });
        toast(t("form.saved"));
        done();
      } catch (err) {
        mount(errors, errorBox(err));
      }
    },
  },
    h("h3", null, icon("folder", 15), t("projects.new")),
    h("div", { class: "grid-2" },
      h("label", { class: "field" }, h("span", { class: "field-label" }, t("form.name")), h("input", { class: "mono", required: true, placeholder: "work", oninput: (e) => { m.name = e.target.value; } })),
      h("label", { class: "field" }, h("span", { class: "field-label" }, t("projects.description")), h("input", { oninput: (e) => { m.description = e.target.value; } }))),
    h("div", { class: "field" }, h("span", { class: "field-label" }, t("projects.color")), colorsEl),
    errors,
    h("button", { class: "btn primary", type: "submit" }, icon("plus", 15), t("projects.create")));
}

// ------------------------------------------------------------ access

/** HTTPS status: the CA fingerprint to compare, and the CA to download. */
function httpsCard() {
  const tls = state.info.tls || {};
  const status = !tls.enabled ? pill(t("settings.httpsOff"), "warn") : tls.custom ? pill(t("settings.httpsCustom"), "ok") : pill(t("settings.httpsOn"), "ok");
  return h("div", { class: "card" },
    h("div", { class: "card-head" }, h("h3", null, icon("shield", 15), "HTTPS"), status),
    h("p", { class: "hint" }, tls.enabled ? t("settings.httpsHint") : t("settings.httpsOffHint")),
    tls.caHash ? [
      h("div", { class: "field-label", style: { marginTop: "10px" } }, t("settings.caFingerprint")),
      copyBox(tls.caHash),
      h("div", { class: "row", style: { marginTop: "10px" } },
        h("a", { class: "btn small", href: "/ca.crt", download: "flotilla-ca.crt" }, icon("download", 14), t("settings.downloadCA"))),
      h("p", { class: "hint", style: { marginTop: "8px" } }, t("settings.caBrowserHint")),
    ] : null);
}

function accessTab() {
  const tokenBox = h("div");
  const connectBox = h("div");
  let token = null;
  function drawToken() {
    mount(tokenBox,
      token ? copyBox(token) : iconButton("eye", t("settings.showToken"), (e) => busy(e.currentTarget, async () => { token = (await get("/api/auth/token")).token; drawToken(); })),
      token ? iconButton("refresh", t("settings.regenerate"), async (e) => {
        if (!await confirmDialog({ title: t("settings.regenerate"), message: t("settings.regenerateConfirm"), confirmLabel: t("settings.regenerate"), danger: true })) return;
        await busy(e.currentTarget, async () => { token = (await post("/api/auth/token")).token; toast(t("settings.regenerated")); drawToken(); });
      }, "small danger") : null);
    drawConnect();
  }
  function drawConnect() {
    const info = state.info;
    if (!info.remoteAccess) {
      mount(connectBox, h("p", null, t("settings.remoteOff")), copyBox("flotilla up --remote"), h("p", { class: "hint" }, t("settings.remoteOffHint")));
      return;
    }
    const urls = info.serverURLs?.length ? info.serverURLs : [location.origin];
    mount(connectBox, h("p", null, t("settings.connectStep1")), h("p", null, t("settings.connectStep2")),
      urls.map((u) => copyBox(`flotilla agent --server ${u} --token ${token || "<TOKEN>"}${info.tls?.caHash ? ` --ca-hash ${info.tls.caHash}` : ""}`)),
      token ? null : h("p", { class: "hint" }, t("settings.connectNeedToken")),
      h("p", { class: "hint" }, t("settings.connectHint")));
  }
  drawToken();
  return h("div", { class: "grid-2" },
    h("div", null,
      h("div", { class: "card" }, h("h3", null, icon("server", 15), t("settings.connectTitle")), connectBox),
      httpsCard(),
      h("div", { class: "card" }, h("h3", null, icon("key", 15), t("settings.tokenTitle")), h("p", { class: "hint" }, t("settings.tokenHint")), tokenBox)),
    h("div", { class: "card" }, h("h3", null, icon("users", 15), t("settings.peopleTitle")),
      h("p", { class: "muted" }, t("settings.peopleHint")),
      h("a", { class: "btn", href: "#/access?users" }, icon("shield", 15), t("settings.openAccess"))));
}
