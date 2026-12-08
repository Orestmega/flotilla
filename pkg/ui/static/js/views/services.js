// Services: list, detail and form.
import { post, put, del, enc } from "../api.js";
import { h, mount, patch, age, toast, confirmDialog, infoGrid, fmtKV, parseKV, pill, emptyState, iconButton, allow } from "../dom.js";
import { icon } from "../icons.js";
import { t } from "../i18n.js";
import { state, service, servicePods, serviceURL, podApp, PROJECT_LABEL, projOf } from "../state.js";
import { pageHeader, breadcrumb, eventsTable, errorBox, podStatusPill } from "./common.js";

function targetApps(s) {
  return [...new Set(servicePods(s).map(podApp).filter(Boolean))];
}

export function renderList(root) {
  const body = h("div");
  mount(root,
    pageHeader(t("nav.services"), t("services.subtitle"), h("a", { class: "btn primary", href: "#/services/new", can: ["create", "services"] }, icon("plus", 15), t("services.new"))),
    body);
  function draw() {
    if (!state.services.length) return patch(body, emptyState("globe", t("services.empty"), t("services.emptyHint"), h("a", { class: "btn primary", href: "#/services/new", can: ["create", "services"] }, icon("plus", 15), t("services.new"))));
    patch(body, h("div", { class: "table-wrap" }, h("table", null,
      h("thead", null, h("tr", null, ["services.name", "services.address", "services.target", "services.backends", "pods.age"].map((k) => h("th", null, t(k))))),
      h("tbody", null, state.services.map((s) => {
        const n = (s.status.endpoints || []).length;
        return h("tr", null,
          h("td", null, h("a", { href: `#/services/${enc(s.metadata.name)}`, class: "strong" }, s.metadata.name)),
          h("td", null, s.spec.ports.map((p) => h("a", { href: serviceURL(p.port), target: "_blank", rel: "noopener", class: "ext" }, `${location.hostname}:${p.port}`))),
          h("td", null, targetApps(s).map((a) => h("a", { href: `#/apps/${enc(a)}` }, a)), targetApps(s).length ? null : h("span", { class: "muted mono small" }, fmtKV(s.spec.selector))),
          h("td", null, pill(String(n), n ? "ok" : "bad")),
          h("td", { class: "faint" }, age(s.metadata.creationTimestamp)));
      })))));
  }
  draw();
  return { update: draw };
}

export function renderDetail(root, { name }) {
  function draw() {
    const s = service(name);
    if (!s) return patch(root, breadcrumb(h("a", { href: "#/services" }, t("nav.services")), name), emptyState("globe", t("services.notFound")));
    const eps = s.status.endpoints || [];
    patch(root,
      breadcrumb(h("a", { href: "#/services" }, t("nav.services")), name),
      pageHeader(name, t("services.detailSubtitle"),
        h("a", { class: "btn", href: serviceURL(s.spec.ports[0].port), target: "_blank", rel: "noopener" }, icon("external", 15), t("apps.open")),
        h("a", { class: "btn", href: `#/services/${enc(name)}/edit`, can: ["update", "services", projOf(s)] }, icon("edit", 15), t("common.edit")),
        allow("delete", "services", projOf(s)) && iconButton("trash", "", () => remove(name), "danger icon-only")),
      h("div", { class: "card" }, infoGrid([
        [t("services.address"), s.spec.ports.map((p) => h("div", null, h("a", { href: serviceURL(p.port), target: "_blank", rel: "noopener", class: "ext" }, `${location.hostname}:${p.port}`), h("span", { class: "muted" }, ` → ${t("services.instancePort")} ${p.targetPort || "—"}`)))],
        [t("services.target"), targetApps(s).length ? targetApps(s).map((a) => h("a", { href: `#/apps/${enc(a)}` }, a)) : "—"],
        [t("services.selector"), h("code", null, fmtKV(s.spec.selector))],
      ])),
      h("div", { class: "card" },
        h("h3", null, t("services.backendsTitle", { n: eps.length })),
        h("p", { class: "hint" }, t("services.backendsHint")),
        eps.length ? h("table", null,
          h("thead", null, h("tr", null, ["pods.name", "pods.status", "pods.node", "pods.address"].map((k) => h("th", null, t(k))))),
          h("tbody", null, eps.map((e) => {
            const p = state.pods.find((x) => x.metadata.name === e.pod);
            return h("tr", null,
              h("td", { class: "mono" }, h("a", { href: `#/pods/${enc(e.pod)}` }, e.pod)),
              h("td", null, p ? podStatusPill(p) : "—"),
              h("td", null, e.node),
              h("td", { class: "mono small" }, Object.values(e.addresses).join(", ")));
          }))) : h("div", { class: "alert warn" }, t("services.noBackends"))),
      h("h3", { class: "section-title" }, t("apps.tabEvents")),
      h("div", { class: "card" }, eventsTable(state.events.filter((e) => e.involvedObject.name === name), { showObject: false })));
  }
  draw();
  return { update: draw };
}

export function renderForm(root, { name }) {
  const existing = name ? service(name) : null;
  if (name && !existing) {
    mount(root, emptyState("globe", t("services.notFound")));
    return {};
  }
  const errors = h("div");
  const port0 = existing?.spec.ports[0];
  const nameInput = h("input", { value: existing?.metadata.name || "", required: true, readOnly: Boolean(existing), class: "mono", placeholder: "my-service" });
  const portInput = h("input", { type: "number", min: 1, max: 65535, required: true, value: port0?.port || "", placeholder: "8080" });
  const currentApp = existing ? targetApps(existing)[0] : "";
  const appSelect = h("select", null,
    h("option", { value: "" }, t("services.chooseApp")),
    state.all.deployments.map((d) => h("option", { value: d.metadata.name, selected: d.metadata.name === currentApp }, d.metadata.name)),
    h("option", { value: "__custom", selected: Boolean(existing && !currentApp) }, t("services.customSelector")));
  const selectorInput = h("input", { class: "mono", value: existing ? fmtKV(existing.spec.selector) : "", placeholder: "app=my-app" });
  const selectorField = h("label", { class: "field" }, h("span", { class: "field-label" }, t("services.selector")), selectorInput, h("span", { class: "hint" }, t("services.selectorHint")));
  const targetInput = h("input", { class: "mono", value: port0?.targetPort || "http", placeholder: "http" });
  const syncSelector = () => selectorField.classList.toggle("hidden", appSelect.value !== "__custom");
  appSelect.addEventListener("change", syncSelector);

  const submit = h("button", { class: "btn primary", type: "submit" }, existing ? t("form.save") : t("services.create"));
  mount(root,
    breadcrumb(h("a", { href: "#/services" }, t("nav.services")), existing ? name : t("services.new")),
    pageHeader(existing ? t("services.editTitle", { name }) : t("services.newTitle"), t("services.formSubtitle")),
    h("form", {
      class: "form",
      onsubmit: async (e) => {
        e.preventDefault();
        mount(errors);
        let selector;
        if (appSelect.value === "__custom") selector = parseKV(selectorInput.value);
        else if (appSelect.value) {
          const d = state.all.deployments.find((x) => x.metadata.name === appSelect.value);
          selector = { ...(d.spec.template.metadata.labels || { app: d.metadata.name }) };
          delete selector["pod-template-hash"];
          delete selector[PROJECT_LABEL];
        } else return mount(errors, errorBox(t("services.errApp")));
        const body = existing ? structuredClone(existing) : { metadata: { name: nameInput.value.trim(), labels: state.project ? { [PROJECT_LABEL]: state.project } : undefined }, spec: {} };
        body.apiVersion = "flotilla/v1";
        body.kind = "Service";
        delete body.status;
        delete body.metadata.resourceVersion;
        const target = targetInput.value.trim() || "http";
        body.spec.selector = selector;
        body.spec.ports = [{ name: target.match(/^\d+$/) ? "port" : target, port: Number(portInput.value), targetPort: target }];
        submit.disabled = true;
        try {
          if (existing) await put(`/api/v1/services/${enc(name)}`, body);
          else await post("/api/v1/services", body);
          toast(t("form.saved"));
          location.hash = `#/services/${enc(body.metadata.name)}`;
        } catch (err) {
          mount(errors, errorBox(err));
        } finally {
          submit.disabled = false;
        }
      },
    },
      h("section", { class: "card" },
        h("label", { class: "field" }, h("span", { class: "field-label" }, t("services.name")), nameInput, h("span", { class: "hint" }, t("form.nameHint"))),
        h("label", { class: "field" }, h("span", { class: "field-label" }, t("services.port")), portInput, h("span", { class: "hint" }, t("services.portHint"))),
        h("label", { class: "field" }, h("span", { class: "field-label" }, t("services.target")), appSelect),
        selectorField,
        h("label", { class: "field" }, h("span", { class: "field-label" }, t("services.instancePort")), targetInput, h("span", { class: "hint" }, t("services.instancePortHint")))),
      errors,
      h("div", { class: "form-actions" }, submit, h("a", { class: "btn", href: existing ? `#/services/${enc(name)}` : "#/services" }, t("common.cancel")))));
  syncSelector();
  return {};
}

async function remove(name) {
  const ok = await confirmDialog({ title: t("services.deleteTitle"), message: t("services.deleteConfirm", { name }), confirmLabel: t("common.delete"), danger: true });
  if (!ok) return;
  try {
    await del(`/api/v1/services/${enc(name)}`);
    toast(t("services.deleted", { name }));
    location.hash = "#/services";
  } catch (e) {
    toast(e.message, "bad");
  }
}
