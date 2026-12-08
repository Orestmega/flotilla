// Routes (ingress): send http://host/path to services through the gateway.
import { post, put, del, enc } from "../api.js";
import { h, mount, patch, age, toast, confirmDialog, emptyState, iconButton, button, allow } from "../dom.js";
import { icon } from "../icons.js";
import { t } from "../i18n.js";
import { state, ingressURL, PROJECT_LABEL, projOf } from "../state.js";
import { pageHeader, breadcrumb, errorBox } from "./common.js";

const NAME_RE = /^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$/;

function gatewayInfo() {
  const addr = state.info.ingress;
  if (!addr) return h("div", { class: "alert warn" }, t("routes.gatewayOff"));
  return h("div", { class: "alert info row" }, icon("route", 15), t("routes.gatewayOn", { addr }));
}

function svcEndpoints(name) {
  const s = state.all.services.find((x) => x.metadata.name === name);
  return s ? (s.status.endpoints || []).length : -1;
}

export function renderList(root) {
  const body = h("div");
  mount(root,
    pageHeader(t("nav.routes"), t("routes.subtitle"), h("a", { class: "btn primary", href: "#/routes/new", can: ["create", "ingresses"] }, icon("plus", 15), t("routes.new"))),
    gatewayInfo(),
    body);
  function draw() {
    if (!state.ingresses.length) {
      return patch(body, emptyState("route", t("routes.empty"), t("routes.emptyHint"), h("a", { class: "btn primary", href: "#/routes/new", can: ["create", "ingresses"] }, icon("plus", 15), t("routes.new"))));
    }
    patch(body, h("div", { class: "cards" }, state.ingresses.map((ing) => h("div", { class: "card" },
      h("div", { class: "card-head" }, h("h3", null, icon("route", 15), ing.metadata.name),
        h("div", { class: "row" },
          h("a", { class: "btn small", href: `#/routes/${enc(ing.metadata.name)}/edit`, can: ["update", "ingresses", projOf(ing)] }, icon("edit", 13), t("common.edit")),
          allow("delete", "ingresses", projOf(ing)) && iconButton("trash", "", async () => {
            if (!await confirmDialog({ title: t("routes.deleteTitle"), message: t("routes.deleteConfirm", { name: ing.metadata.name }), confirmLabel: t("common.delete"), danger: true })) return;
            await del(`/api/v1/ingresses/${enc(ing.metadata.name)}`);
            toast(t("apps.deleted", { name: ing.metadata.name }));
          }, "small danger icon-only"))),
      ing.spec.rules.flatMap((r) => r.paths.map((p) => {
        const n = svcEndpoints(p.service);
        return h("div", { class: "route-line" },
          h("a", { href: ingressURL(r.host, p.path), target: "_blank", rel: "noopener" }, (r.host || "*") + p.path),
          h("span", { class: "arrow" }, "→"),
          h("a", { href: `#/services/${enc(p.service)}` }, p.service),
          n < 0 ? h("span", { class: "pill bad" }, t("routes.noService")) : h("span", { class: `pill ${n ? "ok" : "warn"}` }, String(n)),
          p.stripPrefix ? h("span", { class: "tag" }, t("routes.strip")) : null);
      })),
      h("div", { class: "faint small", style: { marginTop: "8px" } }, age(ing.metadata.creationTimestamp))))));
  }
  draw();
  return { update: draw };
}

export function renderForm(root, { name }) {
  const existing = name ? state.all.ingresses.find((i) => i.metadata.name === name) : null;
  const rows = existing
    ? existing.spec.rules.flatMap((r) => r.paths.map((p) => ({ host: r.host || "", path: p.path, service: p.service, strip: Boolean(p.stripPrefix) })))
    : [{ host: "", path: "/", service: state.services[0]?.metadata.name || "", strip: false }];
  let ingName = existing?.metadata.name || "";
  const errors = h("div");
  const rowsEl = h("div", { class: "kv-rows" });
  const drawRows = () => mount(rowsEl,
    h("div", { class: "kv-row three hint", style: { gridTemplateColumns: "1.2fr 1fr 1.2fr auto auto" } }, h("span", null, t("routes.host")), h("span", null, t("routes.path")), h("span", null, t("routes.service")), h("span", null, t("routes.strip")), h("span")),
    rows.map((r, i) => h("div", { class: "kv-row", style: { gridTemplateColumns: "1.2fr 1fr 1.2fr auto auto" } },
      h("input", { value: r.host, placeholder: t("routes.anyHost"), class: "mono", oninput: (e) => { r.host = e.target.value; } }),
      h("input", { value: r.path, placeholder: "/", class: "mono", oninput: (e) => { r.path = e.target.value; } }),
      h("select", { onchange: (e) => { r.service = e.target.value; } }, h("option", { value: "" }, "—"), state.all.services.map((s) => h("option", { value: s.metadata.name, selected: s.metadata.name === r.service }, s.metadata.name))),
      h("input", { type: "checkbox", checked: r.strip, title: t("routes.stripHint"), onchange: (e) => { r.strip = e.target.checked; } }),
      h("button", { type: "button", class: "icon-btn", onclick: () => { rows.splice(i, 1); drawRows(); } }, icon("x", 15)))),
    button("+ " + t("routes.addRoute"), () => { rows.push({ host: "", path: "/", service: "", strip: false }); drawRows(); }, "small"));
  drawRows();
  const submit = h("button", { class: "btn primary", type: "submit" }, icon("check", 15), existing ? t("form.save") : t("routes.create"));
  mount(root,
    breadcrumb(h("a", { href: "#/routes" }, t("nav.routes")), existing ? existing.metadata.name : t("routes.new")),
    pageHeader(existing ? t("form.editTitle", { name: existing.metadata.name }) : t("routes.new"), t("routes.formHint")),
    gatewayInfo(),
    h("form", {
      class: "form",
      onsubmit: async (e) => {
        e.preventDefault();
        mount(errors);
        if (!existing && !NAME_RE.test(ingName)) return mount(errors, errorBox(t("form.errName")));
        const byHost = new Map();
        for (const r of rows) {
          if (!r.service) continue;
          const host = r.host.trim();
          if (!byHost.has(host)) byHost.set(host, []);
          byHost.get(host).push({ path: r.path.trim() || "/", service: r.service, stripPrefix: r.strip || undefined });
        }
        if (!byHost.size) return mount(errors, errorBox(t("routes.errEmpty")));
        const body = {
          apiVersion: "flotilla/v1", kind: "Ingress",
          metadata: existing ? { ...existing.metadata, resourceVersion: undefined } : { name: ingName, labels: state.project ? { [PROJECT_LABEL]: state.project } : undefined },
          spec: { rules: [...byHost].map(([host, paths]) => ({ host: host || undefined, paths })) },
        };
        submit.disabled = true;
        try {
          if (existing) await put(`/api/v1/ingresses/${enc(existing.metadata.name)}`, body);
          else await post("/api/v1/ingresses", body);
          toast(t("form.saved"));
          location.hash = "#/routes";
        } catch (err) {
          mount(errors, errorBox(err));
        } finally {
          submit.disabled = false;
        }
      },
    },
      h("section", { class: "card" },
        !existing ? h("label", { class: "field" }, h("span", { class: "field-label" }, t("form.name")), h("input", { class: "mono", required: true, placeholder: "main", oninput: (e) => { ingName = e.target.value; } })) : null,
        h("div", { class: "field" }, h("span", { class: "field-label" }, t("routes.rules")), rowsEl, h("span", { class: "hint" }, t("routes.rulesHint")))),
      errors,
      h("div", { class: "form-actions" }, submit, h("a", { class: "btn", href: "#/routes" }, t("common.cancel")))));
  return {};
}
