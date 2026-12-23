// Settings: appearance, notifications, projects, connecting computers.
import { get, post, put, enc } from "../api.js";
import { h, mount, patch, busy, toast, confirmDialog, copyBox, infoGrid, iconButton, age, pill, emptyState, allow } from "../dom.js";
import { icon } from "../icons.js";
import { t, lang, languages } from "../i18n.js";
import { state } from "../state.js";
import { pageHeader, tabs, urlTab, askAndDelete, field, fieldGroup, segmented, submitForm, serverText } from "./common.js";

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
  let active = urlTab() || "general";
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
  const themeSwitch = new MutationObserver(draw); // it may also be switched from the top bar
  themeSwitch.observe(document.documentElement, { attributes: true, attributeFilter: ["data-theme"] });
  return { update: () => { if (["notify", "projects"].includes(active)) draw(); }, destroy: () => themeSwitch.disconnect() };
}

// ------------------------------------------------------------ general

function generalTab() {
  const i = state.info;
  const setTheme = (theme, e) => {
    const r = e.currentTarget.getBoundingClientRect();
    window.dispatchEvent(new CustomEvent("flotilla:theme", { detail: { theme, origin: { x: r.left + r.width / 2, y: r.top + r.height / 2 } } }));
  };
  const setLanguage = (code) => { if (code !== lang()) window.dispatchEvent(new CustomEvent("flotilla:lang", { detail: { lang: code } })); };
  return h("div", { class: "grid-2" },
    h("div", { class: "stack" },
      h("div", { class: "card" }, h("h3", null, icon("sun", 15), t("settings.theme")),
        segmented([["dark", t("settings.dark"), "moon"], ["light", t("settings.light"), "sun"]], () => document.documentElement.dataset.theme, setTheme)),
      h("div", { class: "card" }, h("h3", null, icon("globe", 15), t("settings.language")), segmented(languages, lang, setLanguage))),
    h("div", { class: "card" }, h("h3", null, icon("sparkles", 15), t("settings.about")), infoGrid([
      [t("settings.version"), (i.version || "?") + (i.commit && i.commit !== "unknown" ? ` (${i.commit})` : "")],
      [t("settings.system"), `${i.os}/${i.arch}`],
      [t("settings.dataDir"), i.dataDir ? h("code", null, i.dataDir) : null],
      [t("settings.gateway"), i.ingress ? h("code", null, i.ingress) : t("settings.gatewayOff")],
      [t("settings.cli"), h("code", null, "flotilla get pods")],
    ]), h("p", { class: "hint", style: { marginTop: "12px" } }, t("settings.cliHint"))));
}

// ------------------------------------------------------------ notifications

function notifyTab() {
  const channels = state.all.notificationchannels;
  return [
    channels.length ? h("div", { class: "cards" }, channels.map(channelCard)) : emptyState("bell", t("notify.empty"), t("notify.emptyHint")),
    allow("create", "notificationchannels", "") ? kept("channel", channelForm) : null,
  ];
}

function channelCard(c) {
  const name = c.metadata.name, url = `/api/v1/notificationchannels/${enc(name)}`;
  return h("div", { class: "card", "data-key": name },
    h("div", { class: "card-head" },
      h("h3", null, icon(CHANNEL_ICONS[c.spec.type] || "bell", 15), name, h("span", { class: "tag" }, t(`notify.type.${c.spec.type}`, {}, c.spec.type))),
      c.spec.disabled ? pill(t("notify.off"), "muted") : c.status.lastError ? pill(t("notify.error"), "bad") : pill(t("notify.on"), "ok")),
    h("div", { class: "chips" }, (c.spec.events || []).map((e) => h("span", { class: "tag" }, t("notify.ev." + e)))),
    c.status.lastError ? serverText("div", "alert bad small", c.status.lastError) : null,
    h("div", { class: "faint small", style: { marginTop: "10px" } }, c.status.lastSent ? t("notify.lastSent", { age: age(c.status.lastSent) }) : t("notify.neverSent")),
    !allow("update", "notificationchannels", "") ? null : h("div", { class: "row", style: { marginTop: "12px" } },
      iconButton("send", t("notify.test"), (e) => busy(e.currentTarget, async () => {
        await post(`${url}/test`);
        toast(t("notify.testSent"));
      }), "small"),
      iconButton(c.spec.disabled ? "play" : "pause", c.spec.disabled ? t("notify.enable") : t("notify.disable"), (e) => busy(e.currentTarget, async () => {
        const cur = await get(url);
        cur.spec.disabled = !cur.spec.disabled;
        delete cur.metadata.resourceVersion;
        await put(url, cur);
      }), "small"),
      h("div", { class: "spacer" }),
      iconButton("trash", t("common.delete"), () => askAndDelete({ title: t("notify.delete"), message: t("notify.deleteConfirm", { name }), path: url, said: t("apps.deleted", { name }) }), "small danger icon-only")));
}

function channelForm(done) {
  const m = { name: "", type: "telegram", token: "", chat: "", url: "", events: [...EVENTS] };
  const errors = h("div");
  const fields = h("div");
  const drawFields = () => {
    mount(fields, m.type === "telegram"
      ? h("div", { class: "grid-2" },
        field(t("notify.botToken"), h("input", { type: "password", autocomplete: "new-password", "data-1p-ignore": "", "data-lpignore": "true", value: m.token, oninput: (e) => { m.token = e.target.value; } }), t("notify.botTokenHint")),
        field(t("notify.chatId"), h("input", { class: "mono", autocomplete: "off", value: m.chat, oninput: (e) => { m.chat = e.target.value; } }), t("notify.chatIdHint")))
      : field(t("notify.url"), h("input", { class: "mono", value: m.url, placeholder: "https://…", oninput: (e) => { m.url = e.target.value; } }), t("notify.urlHint." + m.type)));
  };
  drawFields();
  const submit = h("button", { class: "btn primary", type: "submit" }, icon("plus", 15), t("notify.add"));
  return h("form", {
    class: "card form",
    onsubmit: (e) => {
      e.preventDefault();
      const spec = { type: m.type, events: m.events };
      if (m.type === "telegram") Object.assign(spec, { telegramToken: m.token.trim(), telegramChatID: m.chat.trim() });
      else spec.url = m.url.trim();
      submitForm(submit, errors, async () => {
        await post("/api/v1/notificationchannels", { apiVersion: "flotilla/v1", kind: "NotificationChannel", metadata: { name: m.name.trim() }, spec });
        await post(`/api/v1/notificationchannels/${enc(m.name.trim())}/test`).then(() => toast(t("notify.testSent"))).catch((err) => toast(err.message, "bad"));
        done();
      });
    },
  },
    h("h3", null, icon("plus", 15), t("notify.new")),
    field(t("notify.name"), h("input", { class: "mono", autocomplete: "off", required: true, placeholder: "my-telegram", oninput: (e) => { m.name = e.target.value; } })),
    fieldGroup(t("notify.where"), segmented(["telegram", "discord", "slack", "webhook"].map((v) => [v, t("notify.type." + v), CHANNEL_ICONS[v]]), () => m.type, (v) => { m.type = v; drawFields(); })),
    fields,
    fieldGroup(t("notify.events"), h("div", { class: "row" }, EVENTS.map((ev) => h("label", { class: "check", style: { marginRight: "12px" } },
      h("input", { type: "checkbox", checked: true, onchange: (e) => { m.events = e.target.checked ? [...m.events, ev] : m.events.filter((x) => x !== ev); } }), t("notify.ev." + ev))))),
    errors,
    h("div", { class: "row" }, submit, h("span", { class: "hint" }, t("notify.addHint"))));
}

// ------------------------------------------------------------ projects

function projectsTab() {
  const projects = state.all.projects;
  const count = (p) => ["deployments", "daemonsets", "cronjobs", "services"].reduce((a, r) => a + state.all[r].filter((o) => o.metadata.labels?.["flotilla.io/project"] === p).length, 0);
  return [
    h("p", { class: "muted", style: { marginTop: 0 } }, t("projects.hint")),
    projects.length ? h("div", { class: "table-wrap", style: { marginBottom: "16px" } }, h("table", null, h("tbody", null, projects.map((p) => h("tr", { "data-key": p.metadata.name },
      h("td", null, h("div", { class: "name-cell" }, h("span", { class: "project-dot", style: { background: p.spec.color || "var(--accent)", width: "12px", height: "12px" } }), h("b", null, p.metadata.name))),
      h("td", { class: "muted" }, p.spec.description || ""),
      h("td", { class: "faint" }, t("projects.items", { n: count(p.metadata.name) })),
      h("td", null, h("div", { class: "row-actions" }, allow("delete", "projects", "") && iconButton("trash", t("common.delete"), () => askAndDelete({
        title: t("projects.delete"), message: t("projects.deleteConfirm", { name: p.metadata.name }), path: `/api/v1/projects/${enc(p.metadata.name)}`, said: t("apps.deleted", { name: p.metadata.name }),
      }), "small danger icon-only")))))))) : null,
    allow("create", "projects", "") ? kept("project", projectForm) : null,
  ];
}

function projectForm(done) {
  const m = { name: "", description: "", color: COLORS[0] };
  const errors = h("div");
  const submit = h("button", { class: "btn primary", type: "submit" }, icon("plus", 15), t("projects.create"));
  const swatch = (c) => h("button", {
    type: "button", class: `swatch ${m.color === c ? "active" : ""}`, style: { "--c": c }, "aria-label": c,
    onclick: (e) => {
      m.color = c;
      for (const b of e.currentTarget.parentElement.children) b.classList.toggle("active", b === e.currentTarget);
    },
  });
  return h("form", {
    class: "card form",
    onsubmit: (e) => {
      e.preventDefault();
      submitForm(submit, errors, async () => {
        await post("/api/v1/projects", { apiVersion: "flotilla/v1", kind: "Project", metadata: { name: m.name.trim() }, spec: { description: m.description, color: m.color } });
        toast(t("form.saved"));
        done();
      });
    },
  },
    h("h3", null, icon("folder", 15), t("projects.new")),
    h("div", { class: "grid-2" },
      field(t("form.name"), h("input", { class: "mono", required: true, placeholder: "work", oninput: (e) => { m.name = e.target.value; } })),
      field(t("projects.description"), h("input", { oninput: (e) => { m.description = e.target.value; } }))),
    fieldGroup(t("projects.color"), h("div", { class: "swatches" }, COLORS.map(swatch))),
    errors,
    submit);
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
        const btn = e.currentTarget; // the event forgets it while the question is open
        if (!await confirmDialog({ title: t("settings.regenerate"), message: t("settings.regenerateConfirm"), confirmLabel: t("settings.regenerate"), danger: true })) return;
        await busy(btn, async () => { token = (await post("/api/auth/token")).token; toast(t("settings.regenerated")); drawToken(); });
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
    h("div", { class: "stack" },
      h("div", { class: "card" }, h("h3", null, icon("server", 15), t("settings.connectTitle")), connectBox),
      httpsCard(),
      h("div", { class: "card" }, h("h3", null, icon("key", 15), t("settings.tokenTitle")), h("p", { class: "hint", style: { marginBottom: "12px" } }, t("settings.tokenHint")), tokenBox)),
    h("div", { class: "card" }, h("h3", null, icon("users", 15), t("settings.peopleTitle")),
      h("p", { class: "muted" }, t("settings.peopleHint")),
      h("a", { class: "btn", href: "#/access?users" }, icon("shield", 15), t("settings.openAccess"))));
}
