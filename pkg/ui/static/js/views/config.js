// Config maps and secrets: shared settings and passwords for apps.
import { post, put, enc } from "../api.js";
import { h, mount, patch, age, toast, emptyState, iconButton, copyText, allow } from "../dom.js";
import { icon } from "../icons.js";
import { t } from "../i18n.js";
import { state, usedBy, PROJECT_LABEL, projOf } from "../state.js";
import { pageHeader, breadcrumb, errorBox, objectLink, noMatches, notThere, askAndDelete, field, fieldGroup, segmented, submitForm } from "./common.js";

const NAME_RE = /^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$/;
const kindOf = (k) => (k === "secret" ? "Secret" : "ConfigMap");
const resourceOf = (k) => (k === "secret" ? "secrets" : "configmaps");

export function renderList(root) {
  let query = "";
  const body = h("div");
  const search = h("input", { type: "search", class: "search", placeholder: t("common.search"), "aria-label": t("common.search"), oninput: (e) => { query = e.target.value.trim().toLowerCase(); draw(); } });
  const toolbar = h("div", { class: "toolbar" }, search);
  mount(root,
    pageHeader(t("nav.config"), t("config.subtitle"), h("a", { class: "btn primary", href: "#/config/new", can: ["create", "configmaps"] }, icon("plus", 15), t("config.new"))),
    toolbar, body);
  function draw() {
    const items = [
      ...state.secrets.map((o) => ({ o, kind: "secret" })),
      ...state.configmaps.map((o) => ({ o, kind: "configmap" })),
    ].filter(({ o }) => o.metadata.name.includes(query));
    const none = !state.secrets.length && !state.configmaps.length;
    toolbar.classList.toggle("hidden", none);
    if (none) {
      return patch(body, emptyState("key", t("config.empty"), t("config.emptyHint"), h("a", { class: "btn primary", href: "#/config/new", can: ["create", "configmaps"] }, icon("plus", 15), t("config.new"))));
    }
    if (!items.length) return patch(body, noMatches(() => { search.value = query = ""; draw(); }));
    return patch(body, h("div", { class: "table-wrap" }, h("table", null,
      h("thead", null, h("tr", null, ["config.name", "config.type", "config.keys", "config.usedBy", "apps.created"].map((k) => h("th", null, t(k))))),
      h("tbody", null, items.map(({ o, kind }) => {
        const keys = Object.keys(o.data || {});
        const users = usedBy(kindOf(kind), o.metadata.name);
        const href = `#/config/${kind}/${enc(o.metadata.name)}`;
        return h("tr", { class: "clickable", "data-key": `${kind}/${o.metadata.name}`, onclick: (e) => { if (!e.target.closest("a")) location.hash = href; } },
          h("td", null, h("div", { class: "name-cell" }, icon(kind === "secret" ? "key" : "file", 16), h("a", { href, class: "strong" }, o.metadata.name))),
          h("td", null, kind === "secret" ? h("span", { class: "tag accent" }, icon("shield", 11), t("config.secret")) : h("span", { class: "tag" }, t("config.configmap"))),
          h("td", { class: "mono small" }, keys.slice(0, 4).join(", ") + (keys.length > 4 ? ` +${keys.length - 4}` : "") || "—",
            o.unreadable?.length ? h("span", { class: "warn-text", title: lost(o) }, " ", icon("alert", 13)) : null),
          h("td", null, users.length ? h("div", { class: "chips" }, users.map((u) => h("span", { class: "tag" }, u.name))) : h("span", { class: "faint" }, "—")),
          h("td", { class: "faint nowrap" }, age(o.metadata.creationTimestamp)));
      })))));
  }
  draw();
  return { update: draw };
}

/** Says which values of a secret cannot be read any more. */
const lost = (secret) => t("ui.unreadable", { keys: secret.unreadable.join(", ") });

function find(kind, name) {
  return (kind === "secret" ? state.all.secrets : state.all.configmaps).find((o) => o.metadata.name === name);
}

export function renderDetail(root, { kind, name }) {
  const opened = performance.now();
  const draw = () => {
    const obj = find(kind, name);
    if (obj) editor(root, kind, obj);
    else mount(root, breadcrumb(h("a", { href: "#/config" }, t("nav.config")), name), notThere("key", t("config.notFound"), opened, draw, "#/config"));
    return Boolean(obj);
  };
  let shown = draw();
  // once shown, live updates must not touch what the user is typing
  return { update: () => { if (!shown) shown = draw(); } };
}

export function renderForm(root) {
  editor(root, "secret", null);
  return {};
}

/** The row that was just added slides in and is ready to be typed in. */
export function added(rowsEl) {
  const row = [...rowsEl.querySelectorAll(".kv-row")].at(-1);
  row.classList.add("enter");
  row.querySelector("input").focus();
}

function editor(root, initialKind, existing) {
  let kind = initialKind;
  const rows = Object.entries(existing?.data || {}).map(([k, v]) => ({ key: k, value: v, show: false }));
  if (!rows.length) rows.push({ key: "", value: "", show: true });
  let name = existing?.metadata.name || "";
  const errors = h("div");
  const rowsEl = h("div", { class: "kv-rows" });
  const drawRows = () => mount(rowsEl,
    rows.map((r, i) => h("div", { class: "kv-row" },
      h("input", { value: r.key, placeholder: kind === "secret" ? "API_KEY" : "MODE", "aria-label": t("config.keys"), class: "mono", autocomplete: "off", spellcheck: "false", oninput: (e) => { r.key = e.target.value; } }),
      h("input", { value: r.value, type: kind === "secret" && !r.show ? "password" : "text", placeholder: t("form.value"), "aria-label": t("form.value"), autocomplete: "new-password", "data-1p-ignore": "", "data-lpignore": "true", spellcheck: "false",
        class: kind === "secret" && !r.show ? "secret-value" : "mono", oninput: (e) => { r.value = e.target.value; } }),
      h("div", { class: "kv-tools" },
        kind === "secret" ? h("button", { type: "button", class: "icon-btn", title: t(r.show ? "ui.hide" : "config.reveal"), onclick: () => { r.show = !r.show; drawRows(); } }, icon(r.show ? "eyeOff" : "eye", 15)) : null,
        h("button", { type: "button", class: "icon-btn", title: t("common.copy"), onclick: () => copyText(r.value) }, icon("copy", 15)),
        h("button", { type: "button", class: "icon-btn", title: t("ui.removeRow"), onclick: () => { rows.splice(i, 1); drawRows(); } }, icon("x", 15))))),
    iconButton("plus", t("config.addKey"), () => { rows.push({ key: "", value: "", show: true }); drawRows(); added(rowsEl); }, "small"));
  drawRows();

  const users = existing ? usedBy(kindOf(kind), existing.metadata.name) : [];
  const submit = h("button", { class: "btn primary", type: "submit" }, icon("check", 15), existing ? t("form.save") : t("config.create"));
  mount(root,
    breadcrumb(h("a", { href: "#/config" }, t("nav.config")), existing ? existing.metadata.name : t("config.new")),
    pageHeader(existing ? [icon(kind === "secret" ? "key" : "file", 20), h("h1", null, existing.metadata.name)] : t("config.new"),
      kind === "secret" ? t("config.secretHint") : t("config.configHint"),
      existing && allow("delete", resourceOf(kind), projOf(existing)) ? iconButton("trash", t("common.delete"), () => askAndDelete({
        title: t("config.deleteTitle"), message: t(users.length ? "config.deleteConfirm" : "config.deleteConfirmUnused", { name: existing.metadata.name, n: users.length }), path: `/api/v1/${resourceOf(kind)}/${enc(existing.metadata.name)}`,
        said: t("apps.deleted", { name: existing.metadata.name }), to: "#/config",
      }), "danger icon-only") : null),
    h("form", {
      class: "form",
      onsubmit: async (e) => {
        e.preventDefault();
        mount(errors);
        if (!existing && !NAME_RE.test(name)) return mount(errors, errorBox(t("form.errName")));
        const data = {};
        for (const r of rows) {
          if (!r.key.trim()) continue;
          if (/[\\/]/.test(r.key)) return mount(errors, errorBox(t("config.errKey", { key: r.key })));
          data[r.key.trim()] = r.value;
        }
        const body = { apiVersion: "flotilla/v1", kind: kindOf(kind), metadata: existing ? { ...existing.metadata, resourceVersion: undefined } : { name, labels: state.project ? { [PROJECT_LABEL]: state.project } : undefined }, data };
        return submitForm(submit, errors, async () => {
          if (existing) await put(`/api/v1/${resourceOf(kind)}/${enc(existing.metadata.name)}`, body);
          else await post(`/api/v1/${resourceOf(kind)}`, body);
          toast(existing ? t("config.savedRestart") : t("form.saved"));
          location.replace(existing ? "#/config" : `#/config/${kind}/${enc(body.metadata.name)}`);
        });
      },
    },
      h("section", { class: "card" },
        !existing ? fieldGroup(t("config.type"), segmented([["secret", t("config.secret"), "key"], ["configmap", t("config.configmap"), "file"]], () => kind, (v) => { kind = v; drawRows(); })) : null,
        !existing ? field(t("config.name"), h("input", { class: "mono", required: true, autofocus: true, placeholder: "my-app-secrets", oninput: (e) => { name = e.target.value; } }), t("form.nameHint")) : null,
        existing?.unreadable?.length ? h("div", { class: "alert warn row" }, icon("alert", 15), h("span", null, lost(existing))) : null,
        fieldGroup(t("config.values"), rowsEl)),
      existing ? h("section", { class: "card" }, h("h3", null, icon("apps", 15), t("config.usedBy")),
        users.length ? h("div", { class: "row" }, users.map((u) => objectLink(u.kind, u.name))) : h("p", { class: "muted" }, t("config.unused")),
        h("p", { class: "hint", style: { marginTop: "10px" } }, t("config.howToUse"))) : null,
      errors,
      h("div", { class: "form-actions" }, submit, h("a", { class: "btn", href: "#/config" }, t("common.cancel")))));
}
