// Config maps and secrets: shared settings and passwords for apps.
import { post, put, del, enc } from "../api.js";
import { h, mount, patch, age, toast, confirmDialog, emptyState, iconButton, button, copyText, allow } from "../dom.js";
import { icon } from "../icons.js";
import { t } from "../i18n.js";
import { state, usedBy, PROJECT_LABEL, projOf } from "../state.js";
import { pageHeader, breadcrumb, errorBox, objectLink } from "./common.js";

const NAME_RE = /^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$/;
const kindOf = (k) => (k === "secret" ? "Secret" : "ConfigMap");
const resourceOf = (k) => (k === "secret" ? "secrets" : "configmaps");

export function renderList(root) {
  let query = "";
  const body = h("div");
  mount(root,
    pageHeader(t("nav.config"), t("config.subtitle"), h("a", { class: "btn primary", href: "#/config/new", can: ["create", "configmaps"] }, icon("plus", 15), t("config.new"))),
    h("div", { class: "toolbar" }, h("input", { type: "search", class: "search", placeholder: t("common.search"), oninput: (e) => { query = e.target.value.toLowerCase(); draw(); } })),
    body);
  function draw() {
    const items = [
      ...state.secrets.map((o) => ({ o, kind: "secret" })),
      ...state.configmaps.map((o) => ({ o, kind: "configmap" })),
    ].filter(({ o }) => o.metadata.name.includes(query));
    if (!state.secrets.length && !state.configmaps.length) {
      return patch(body, emptyState("key", t("config.empty"), t("config.emptyHint"), h("a", { class: "btn primary", href: "#/config/new", can: ["create", "configmaps"] }, icon("plus", 15), t("config.new"))));
    }
    patch(body, h("div", { class: "table-wrap" }, h("table", null,
      h("thead", null, h("tr", null, ["config.name", "config.type", "config.keys", "config.usedBy", "pods.age"].map((k) => h("th", null, t(k))))),
      h("tbody", null, items.map(({ o, kind }) => {
        const keys = Object.keys(o.data || {});
        const users = usedBy(kindOf(kind), o.metadata.name);
        const href = `#/config/${kind}/${enc(o.metadata.name)}`;
        return h("tr", { class: "clickable", onclick: (e) => { if (!e.target.closest("a")) location.hash = href; } },
          h("td", null, h("div", { class: "name-cell" }, icon(kind === "secret" ? "key" : "file", 16), h("a", { href, class: "strong" }, o.metadata.name))),
          h("td", null, kind === "secret" ? h("span", { class: "tag accent" }, icon("shield", 11), t("config.secret")) : h("span", { class: "tag" }, t("config.configmap"))),
          h("td", { class: "mono small" }, keys.slice(0, 4).join(", ") + (keys.length > 4 ? ` +${keys.length - 4}` : "") || "—"),
          h("td", null, users.length ? users.map((u) => h("span", { class: "tag", style: { marginRight: "4px" } }, u.name)) : h("span", { class: "faint" }, "—")),
          h("td", { class: "faint" }, age(o.metadata.creationTimestamp)));
      })))));
  }
  draw();
  return { update: draw };
}

function find(kind, name) {
  return (kind === "secret" ? state.all.secrets : state.all.configmaps).find((o) => o.metadata.name === name);
}

export function renderDetail(root, { kind, name }) {
  const obj = find(kind, name);
  if (!obj) {
    mount(root, breadcrumb(h("a", { href: "#/config" }, t("nav.config")), name), emptyState("key", state.loaded ? t("config.notFound") : t("common.loading")));
    return {};
  }
  editor(root, kind, obj);
  return {};
}

export function renderForm(root) {
  editor(root, "secret", null);
  return {};
}

function editor(root, initialKind, existing) {
  let kind = initialKind;
  const rows = Object.entries(existing?.data || {}).map(([k, v]) => ({ key: k, value: v, show: false }));
  if (!rows.length) rows.push({ key: "", value: "", show: true });
  let name = existing?.metadata.name || "";
  const errors = h("div");
  const rowsEl = h("div", { class: "kv-rows" });
  const typeSeg = h("div", { class: "segmented" });
  const drawType = () => mount(typeSeg,
    [["secret", "key", t("config.secret")], ["configmap", "file", t("config.configmap")]].map(([v, ico, l]) =>
      h("button", { type: "button", class: kind === v ? "active" : "", onclick: () => { kind = v; drawType(); drawRows(); } }, icon(ico, 14), l)));
  const drawRows = () => mount(rowsEl,
    rows.map((r, i) => h("div", { class: "kv-row" },
      h("input", { value: r.key, placeholder: kind === "secret" ? "API_KEY" : "MODE", class: "mono", oninput: (e) => { r.key = e.target.value; } }),
      h("div", { class: "row", style: { flexWrap: "nowrap" } },
        h("input", { value: r.value, type: kind === "secret" && !r.show ? "password" : "text", placeholder: t("form.value"), class: kind === "secret" && !r.show ? "secret-value" : "mono", style: { flex: 1 }, oninput: (e) => { r.value = e.target.value; } }),
        kind === "secret" ? h("button", { type: "button", class: "icon-btn", title: t("config.reveal"), onclick: () => { r.show = !r.show; drawRows(); } }, icon(r.show ? "eyeOff" : "eye", 15)) : null,
        h("button", { type: "button", class: "icon-btn", title: t("common.copy"), onclick: () => copyText(r.value) }, icon("copy", 15))),
      h("button", { type: "button", class: "icon-btn", onclick: () => { rows.splice(i, 1); drawRows(); } }, icon("x", 15)))),
    button("+ " + t("config.addKey"), () => { rows.push({ key: "", value: "", show: true }); drawRows(); }, "small"));
  drawType();
  drawRows();

  const users = existing ? usedBy(kindOf(kind), existing.metadata.name) : [];
  const submit = h("button", { class: "btn primary", type: "submit" }, icon("check", 15), existing ? t("form.save") : t("config.create"));
  mount(root,
    breadcrumb(h("a", { href: "#/config" }, t("nav.config")), existing ? existing.metadata.name : t("config.new")),
    pageHeader(existing ? [icon(kind === "secret" ? "key" : "file", 20), h("h1", null, existing.metadata.name)] : t("config.new"),
      kind === "secret" ? t("config.secretHint") : t("config.configHint"),
      existing && allow("delete", resourceOf(kind), projOf(existing)) ? iconButton("trash", t("common.delete"), async () => {
        if (!await confirmDialog({ title: t("config.deleteTitle"), message: t("config.deleteConfirm", { name: existing.metadata.name, n: users.length }), confirmLabel: t("common.delete"), danger: true })) return;
        await del(`/api/v1/${resourceOf(kind)}/${enc(existing.metadata.name)}`);
        toast(t("apps.deleted", { name: existing.metadata.name }));
        location.hash = "#/config";
      }, "danger") : null),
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
        submit.disabled = true;
        try {
          if (existing) await put(`/api/v1/${resourceOf(kind)}/${enc(existing.metadata.name)}`, body);
          else await post(`/api/v1/${resourceOf(kind)}`, body);
          toast(existing ? t("config.savedRestart") : t("form.saved"));
          location.hash = `#/config/${kind}/${enc(body.metadata.name)}`;
        } catch (err) {
          mount(errors, errorBox(err));
        } finally {
          submit.disabled = false;
        }
      },
    },
      h("section", { class: "card" },
        !existing ? h("label", { class: "field" }, h("span", { class: "field-label" }, t("config.type")), typeSeg) : null,
        !existing ? h("label", { class: "field" }, h("span", { class: "field-label" }, t("config.name")), h("input", { class: "mono", required: true, placeholder: "my-app-secrets", oninput: (e) => { name = e.target.value; } }), h("span", { class: "hint" }, t("form.nameHint"))) : null,
        h("div", { class: "field" }, h("span", { class: "field-label" }, t("config.values")), rowsEl)),
      existing ? h("section", { class: "card" }, h("h3", null, icon("apps", 15), t("config.usedBy")),
        users.length ? h("div", { class: "row" }, users.map((u) => objectLink(u.kind, u.name))) : h("p", { class: "muted" }, t("config.unused")),
        h("p", { class: "hint", style: { marginTop: "10px" } }, t("config.howToUse"))) : null,
      errors,
      h("div", { class: "form-actions" }, submit, h("a", { class: "btn", href: "#/config" }, t("common.cancel")))));
}
