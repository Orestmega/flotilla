// Access: your account, users, service accounts and roles, the Kubernetes
// RBAC way (roles + role bindings, cluster-wide or per project).
import { get, post, put, del, enc } from "../api.js";
import { h, mount, patch, age, dateTime, toast, confirmDialog, modal, emptyState, iconButton, copyBox, avatar, pill, allow, busy, passwordInput } from "../dom.js";
import { icon } from "../icons.js";
import { t } from "../i18n.js";
import { state, grantProjects } from "../state.js";
import { pageHeader, errorBox, tabs, urlTab, field, submitForm, tableSkeleton, askAndDelete } from "./common.js";
import { codeView } from "../code.js";

const VERBS = ["get", "list", "watch", "create", "update", "delete"];
const roleLabel = (r) => t(`role.${r}`, {}, r);
const whereLabel = (project) => (project ? t("access.inProject", { project }) : t("access.inCluster"));

// Everything the page shows, loaded together and refreshed after changes.
const NOTHING = { users: [], serviceaccounts: [], invites: [], roles: [], bindings: [] };
let data = NOTHING;
let loadedFor = null; // whose view of the accounts this is
let redraw = () => {};
let passwordForm = null; // one per visit, so that half-typed passwords survive a redraw

async function load() {
  const me = state.me?.name;
  const list = (path, ok) => (ok ? get(path).then((r) => r.items || []).catch(() => []) : Promise.resolve([]));
  const [users, serviceaccounts, invites, roles, bindings] = await Promise.all([
    list("/api/auth/users", allow("list", "users", "")),
    list("/api/auth/serviceaccounts", allow("list", "serviceaccounts", "")),
    list("/api/auth/invites", allow("list", "invites", "")),
    list("/api/v1/roles", allow("list", "roles", "")),
    list("/api/v1/rolebindings", allow("list", "rolebindings", "")),
  ]);
  data = { users, serviceaccounts, invites, roles, bindings };
  loadedFor = me;
  redraw();
}

export function render(root) {
  let active = urlTab();
  passwordForm = null;
  if (loadedFor !== state.me?.name) {
    data = NOTHING;
    loadedFor = null;
  }
  const body = h("div");
  mount(root, pageHeader(t("nav.access"), t("access.subtitle")), body);
  function draw() {
    const items = [["me", t("access.myAccess"), meTab, "user"]];
    const once = (tab) => () => (loadedFor === null ? tableSkeleton() : tab());
    if (allow("list", "users", "")) items.push(["users", t("access.users"), once(usersTab), "users", data.users.length]);
    if (allow("list", "serviceaccounts", "")) items.push(["sa", t("access.serviceAccounts"), once(serviceAccountsTab), "terminal", data.serviceaccounts.length]);
    if (allow("list", "roles", "")) items.push(["roles", t("access.roles"), once(rolesTab), "shield", data.roles.length]);
    patch(body, tabs(items, active, (k) => { active = k; draw(); }));
  }
  redraw = draw;
  draw();
  load();
  return { update: () => { if (active === "users" || active === "sa") draw(); }, destroy: () => { redraw = () => {}; } }; // "5 min ago" moves on
}

// ------------------------------------------------------------ helpers

function bindingsOf(kind, name) {
  return data.bindings.filter((b) => b.spec.subjects.some((s) => s.kind === kind && s.name === name));
}

function roleChip(b, kind, name) {
  const removable = allow("update", "rolebindings", "") && allow("delete", "rolebindings", "");
  return h("span", { class: "tag role-chip" }, icon("shield", 11), roleLabel(b.spec.role),
    b.spec.project ? h("span", { class: "faint" }, ` · ${b.spec.project}`) : null,
    removable ? h("button", { class: "chip-x", title: t("access.removeRole"), onclick: () => removeRole(b, kind, name) }, icon("x", 11)) : null);
}

async function removeRole(b, kind, name) {
  if (!await confirmDialog({ title: t("access.removeRole"), message: t("access.removeRoleConfirm", { role: roleLabel(b.spec.role), name, where: whereLabel(b.spec.project) }), confirmLabel: t("access.removeRole"), danger: true })) return;
  try {
    const rest = b.spec.subjects.filter((s) => !(s.kind === kind && s.name === name));
    if (rest.length) {
      const cur = await get(`/api/v1/rolebindings/${enc(b.metadata.name)}`);
      cur.spec.subjects = rest;
      await put(`/api/v1/rolebindings/${enc(b.metadata.name)}`, cur);
    } else {
      await del(`/api/v1/rolebindings/${enc(b.metadata.name)}`);
    }
    toast(t("access.roleRemoved"));
    load();
  } catch (e) {
    toast(e.message, "bad");
  }
}

function bindingName(kind, name, role, project) {
  const k = kind === "ServiceAccount" ? "sa" : "user";
  return `${k}-${name}-${role}${project ? `-in-${project}` : ""}`.replace(/_/g, "-");
}

async function addRole(kind, name, role, project) {
  const bname = bindingName(kind, name, role, project);
  const binding = { apiVersion: "flotilla/v1", kind: "RoleBinding", metadata: { name: bname }, spec: { role, project: project || undefined, subjects: [{ kind, name }] } };
  try {
    await post("/api/v1/rolebindings", binding);
  } catch (e) {
    if (e.status !== 409) throw e; // the same binding already exists
  }
}

function roleOptions(selected = "view") {
  const names = data.roles.length ? data.roles.map((r) => r.metadata.name) : ["view", "edit", "admin", "cluster-admin"];
  return names.map((n) => h("option", { value: n, selected: n === selected }, roleLabel(n)));
}

function projectOptions(selected = "") {
  const names = [...new Set([...state.all.projects.map((p) => p.metadata.name), ...grantProjects()])];
  return [h("option", { value: "" }, t("access.wholeCluster")), ...names.map((n) => h("option", { value: n, selected: n === selected }, n))];
}

/** formModal shows a small form in a dialog; onSubmit may return content to show after success. */
function formModal({ title, fields, submitLabel, onSubmit }) {
  const errors = h("div");
  const content = h("div", null, fields, errors);
  let finished = false;
  const close = modal({
    title,
    body: content,
    actions: [
      { label: t("common.cancel"), onClick: (c) => c() },
      {
        label: submitLabel, class: "primary", onClick: (c, btn) => (finished ? c() : submitForm(btn, errors, async () => {
          const after = await onSubmit();
          load();
          if (!after) return c();
          finished = true;
          mount(content, after);
          const foot = content.closest(".modal-box")?.querySelector(".modal-foot");
          if (foot) mount(foot, h("button", { class: "btn primary", type: "button", onclick: c }, t("access.done")));
          return undefined;
        })),
      },
    ],
  });
  return close;
}

function roleHelp() {
  return h("div", { class: "role-help" }, ["view", "edit", "admin", "cluster-admin"].map((r) =>
    h("div", null, h("b", null, roleLabel(r)), " — ", h("span", { class: "muted" }, t(`role.${r}.desc`)))));
}

// ------------------------------------------------------------ me

function meTab() {
  const me = state.me || { kind: "User", name: "?", grants: [] };
  const insecure = me.insecure;
  return h("div", { class: "grid-2" },
    h("div", { class: "stack" },
      h("div", { class: "card me-card" },
        h("div", { class: "me-head" }, avatar(me.name), h("div", null,
          h("h2", null, insecure ? t("access.noLogin") : me.name),
          h("div", { class: "muted" }, insecure ? t("access.noLoginHint") : me.superuser ? t("access.superuser") : t(`access.kind.${me.kind}`, {}, me.kind)))),
        !insecure && !me.superuser ? h("div", null,
          h("h3", null, icon("shield", 15), t("access.yourRoles")),
          me.grants.length ? h("div", { class: "grant-list" }, me.grants.map((g) => h("div", { class: "grant" },
            h("div", null, h("b", null, roleLabel(g.role)), h("span", { class: "faint" }, " · " + whereLabel(g.project))),
            h("div", { class: "muted small" }, t(`role.${g.role}.desc`, {}, ""))))) : h("p", { class: "muted" }, t("access.noRoles"))) : null),
      h("div", { class: "card" }, h("h3", null, icon("terminal", 15), t("access.cliTitle")),
        h("p", { class: "muted" }, t("access.cliHint")),
        copyBox(`flotilla login --server ${location.origin}`),
        copyBox("flotilla auth whoami"),
        copyBox("flotilla auth can-i delete deployments"))),
    me.kind === "User" && !insecure ? (passwordForm ??= passwordCard()) : null);
}

function passwordCard() {
  const current = passwordInput({ autocomplete: "current-password" });
  const next = passwordInput({ autocomplete: "new-password" });
  const repeat = passwordInput({ autocomplete: "new-password" });
  const errors = h("div");
  const submit = h("button", { class: "btn primary", type: "submit" }, t("settings.changePassword"));
  const form = h("form", {
    class: "card form",
    onsubmit: (e) => {
      e.preventDefault();
      mount(errors);
      if (next.input.value !== repeat.input.value) return mount(errors, errorBox(t("auth.mismatch")));
      return submitForm(submit, errors, async () => {
        await post("/api/auth/password", { current: current.input.value, new: next.input.value }).catch((err) => {
          throw err.status === 401 ? new Error(t("settings.wrongCurrent")) : err;
        });
        current.input.value = next.input.value = repeat.input.value = "";
        toast(t("settings.passwordChanged"));
      });
    },
  },
    h("h3", null, icon("key", 15), t("settings.changePassword")),
    field(t("settings.currentPassword"), current.el),
    field(t("auth.newPassword"), next.el),
    field(t("auth.repeat"), repeat.el),
    errors,
    h("div", { class: "row" }, submit),
    h("p", { class: "hint", style: { marginTop: "10px" } }, t("settings.forgotHint")));
  form._keep = true;
  return form;
}

// ------------------------------------------------------------ users

function usersTab() {
  const canCreate = allow("create", "users", "");
  const canInvite = allow("create", "invites", "");
  const canBind = allow("create", "rolebindings", "");
  const canEdit = allow("update", "users", "");
  const canDelete = allow("delete", "users", "");
  const status = (u) => (u.disabled ? pill(t("access.disabled"), "muted") : u.passwordReset ? pill(t("access.passwordReset"), "warn") : pill(t("access.active"), "ok"));
  return h("div", null,
    h("div", { class: "row", style: { marginBottom: "14px" } },
      canInvite ? iconButton("send", t("access.invite"), inviteDialog, "primary") : null,
      canCreate ? iconButton("plus", t("access.addUser"), createUserDialog) : null,
      h("span", { class: "hint" }, t("access.usersHint"))),
    h("div", { class: "table-wrap" }, h("table", null,
      h("thead", null, h("tr", null, [t("access.user"), t("access.roles"), t("access.lastLogin"), t("access.status"), ""].map((x) => h("th", null, x)))),
      h("tbody", null, data.users.map((u) => {
        const me = state.me?.name === u.name && state.me?.kind === "User";
        return h("tr", { "data-key": u.name },
          h("td", null, h("div", { class: "name-cell" }, avatar(u.name), h("b", null, u.name), me ? h("span", { class: "tag accent" }, t("access.you")) : null)),
          h("td", null, h("div", { class: "chips" }, bindingsOf("User", u.name).map((b) => roleChip(b, "User", u.name)),
            canBind ? h("button", { class: "chip-add", onclick: () => addRoleDialog("User", u.name) }, icon("plus", 11), t("access.addRole")) : null,
            !bindingsOf("User", u.name).length && !canBind ? h("span", { class: "faint" }, t("access.noRolesShort")) : null)),
          h("td", { class: "faint nowrap", title: dateTime(u.lastLogin) || undefined }, u.lastLogin ? age(u.lastLogin) : t("access.never")),
          h("td", null, status(u)),
          h("td", null, h("div", { class: "row-actions" },
            canEdit ? iconButton("key", t("ui.setPassword"), () => setPasswordDialog(u.name), "small icon-only") : null,
            canEdit && !me ? iconButton(u.disabled ? "play" : "pause", t(u.disabled ? "ui.turnOn" : "ui.turnOff"), (e) => busy(e.currentTarget, async () => {
              await put(`/api/auth/users/${enc(u.name)}`, { disabled: !u.disabled });
              toast(u.disabled ? t("access.enabled") : t("access.disabledToast"));
              load();
            }), "small icon-only") : null,
            canDelete && !me ? iconButton("trash", t("access.deleteUser"), () => deleteUser(u.name), "small danger icon-only") : null)));
      })))),
    data.invites.length ? h("div", { class: "card", style: { marginTop: "16px" } },
      h("h3", null, icon("send", 15), t("access.pendingInvites")),
      h("table", null, h("tbody", null, data.invites.map((inv) => h("tr", { "data-key": inv.id },
        h("td", null, h("span", { class: "tag" }, roleLabel(inv.role)), " ", h("span", { class: "faint" }, whereLabel(inv.project))),
        h("td", { class: "faint" }, inv.createdBy && inv.createdBy !== "system" ? t("access.invitedBy", { name: inv.createdBy }) : ""),
        h("td", { class: "faint" }, t("access.expiresIn", { date: dateTime(inv.expires) })),
        h("td", null, h("div", { class: "row-actions" }, allow("delete", "invites", "") && iconButton("x", t("access.revoke"), (e) => busy(e.currentTarget, async () => {
          await del(`/api/auth/invites/${enc(inv.id)}`);
          toast(t("access.revoked"));
          load();
        }), "small")))))))) : null);
}

function inviteDialog() {
  const role = h("select", null, roleOptions("view"));
  const project = h("select", null, projectOptions(state.project));
  const hours = h("select", null, [[24, t("access.day")], [168, t("access.week")], [720, t("access.month")]].map(([v, l]) => h("option", { value: v, selected: v === 168 }, l)));
  formModal({
    title: t("access.invite"),
    fields: [h("p", { class: "muted" }, t("access.inviteHint")), field(t("access.role"), role), field(t("access.where"), project, t("access.whereHint")), field(t("access.validFor"), hours), roleHelp()],
    submitLabel: t("access.createLink"),
    onSubmit: async () => {
      const res = await post("/api/auth/invites", { role: role.value, project: project.value, hours: Number(hours.value) });
      const link = `${location.origin}/#/join/${res.token}`;
      return h("div", null, h("p", null, t("access.linkReady", { role: roleLabel(role.value), where: whereLabel(project.value) })), copyBox(link), h("p", { class: "hint" }, t("access.linkOnce")));
    },
  });
}

function createUserDialog() {
  const name = h("input", { class: "mono", placeholder: "olena", autocapitalize: "none", required: true });
  const pw = passwordInput({ autocomplete: "new-password" });
  const role = h("select", null, roleOptions("view"));
  const project = h("select", null, projectOptions(state.project));
  formModal({
    title: t("access.addUser"),
    fields: [field(t("auth.username"), name, t("auth.usernameHint")), field(t("access.tempPassword"), pw.el, t("access.tempPasswordHint")), field(t("access.role"), role), field(t("access.where"), project), roleHelp()],
    submitLabel: t("access.create"),
    onSubmit: async () => {
      await post("/api/auth/users", { username: name.value.trim().toLowerCase(), password: pw.input.value, role: role.value, project: project.value });
      toast(t("access.userCreated", { name: name.value.trim().toLowerCase() }));
    },
  });
}

function addRoleDialog(kind, name) {
  const role = h("select", null, roleOptions("view"));
  const project = h("select", null, projectOptions(""));
  formModal({
    title: t("access.addRoleTo", { name }),
    fields: [field(t("access.role"), role), field(t("access.where"), project, t("access.whereHint")), roleHelp()],
    submitLabel: t("access.addRole"),
    onSubmit: async () => {
      await addRole(kind, name, role.value, project.value);
      toast(t("access.roleAdded"));
    },
  });
}

function setPasswordDialog(name) {
  const pw = passwordInput({ autocomplete: "new-password" });
  formModal({
    title: t("access.setPassword", { name }),
    fields: [field(t("auth.newPassword"), pw.el, t("access.setPasswordHint"))],
    submitLabel: t("common.save"),
    onSubmit: async () => {
      await put(`/api/auth/users/${enc(name)}`, { password: pw.input.value });
      toast(t("settings.passwordChanged"));
    },
  });
}

async function deleteUser(name) {
  if (!await confirmDialog({ title: t("access.deleteUser"), message: t("access.deleteUserConfirm", { name }), confirmLabel: t("common.delete"), danger: true })) return;
  try {
    await del(`/api/auth/users/${enc(name)}`);
    toast(t("access.userDeleted", { name }));
    load();
  } catch (e) {
    toast(e.reason === "LastAdmin" ? t("access.lastAdmin") : e.message, "bad");
  }
}

// ------------------------------------------------------------ service accounts

function serviceAccountsTab() {
  const canBind = allow("create", "rolebindings", "");
  return h("div", null,
    h("div", { class: "row", style: { marginBottom: "14px" } },
      allow("create", "serviceaccounts", "") ? iconButton("plus", t("access.newSA"), createSADialog, "primary") : null,
      h("span", { class: "hint" }, t("access.saHint"))),
    data.serviceaccounts.length ? h("div", { class: "table-wrap" }, h("table", null,
      h("thead", null, h("tr", null, [t("access.name"), t("access.roles"), t("access.created"), ""].map((x) => h("th", null, x)))),
      h("tbody", null, data.serviceaccounts.map((sa) => h("tr", { "data-key": sa.name },
        h("td", null, h("div", { class: "name-cell" }, icon("terminal", 16), h("div", null, h("b", { class: "mono" }, sa.name), sa.description ? h("div", { class: "faint small" }, sa.description) : null))),
        h("td", null, h("div", { class: "chips" }, bindingsOf("ServiceAccount", sa.name).map((b) => roleChip(b, "ServiceAccount", sa.name)),
          canBind ? h("button", { class: "chip-add", onclick: () => addRoleDialog("ServiceAccount", sa.name) }, icon("plus", 11), t("access.addRole")) : null)),
        h("td", { class: "faint nowrap", title: dateTime(sa.created) }, age(sa.created)),
        h("td", null, h("div", { class: "row-actions" },
          allow("update", "serviceaccounts", "") && iconButton("refresh", t("access.newToken"), () => rotateToken(sa.name), "small icon-only"),
          allow("delete", "serviceaccounts", "") && iconButton("trash", t("access.deleteSA"), () => deleteSA(sa.name), "small danger icon-only")))))))) :
      emptyState("terminal", t("access.noSA"), t("access.noSAHint")));
}

function tokenResult(name, token) {
  return h("div", null,
    h("p", null, t("access.tokenReady", { name })),
    copyBox(token),
    h("p", { class: "hint" }, t("access.tokenOnce")),
    copyBox(`flotilla --server ${location.origin} --token ${token} get pods`));
}

function createSADialog() {
  const name = h("input", { class: "mono", placeholder: "github-actions", autocapitalize: "none", required: true });
  const description = h("input", { placeholder: t("access.saDescPlaceholder") });
  const role = h("select", null, roleOptions("edit"));
  const project = h("select", null, projectOptions(state.project));
  formModal({
    title: t("access.newSA"),
    fields: [field(t("access.name"), name, t("auth.usernameHint")), field(t("access.description"), description), field(t("access.role"), role), field(t("access.where"), project), roleHelp()],
    submitLabel: t("access.create"),
    onSubmit: async () => {
      const res = await post("/api/auth/serviceaccounts", { name: name.value.trim().toLowerCase(), description: description.value, role: role.value, project: project.value });
      return tokenResult(res.name, res.token);
    },
  });
}

async function rotateToken(name) {
  if (!await confirmDialog({ title: t("access.newToken"), message: t("access.newTokenConfirm", { name }), confirmLabel: t("access.newToken"), danger: true })) return;
  try {
    const res = await post(`/api/auth/serviceaccounts/${enc(name)}/token`);
    modal({ title: t("access.newToken"), body: tokenResult(name, res.token) });
  } catch (e) {
    toast(e.message, "bad");
  }
}

const deleteSA = (name) => askAndDelete({
  title: t("access.deleteSA"), message: t("access.deleteSAConfirm", { name }), path: `/api/auth/serviceaccounts/${enc(name)}`, said: t("access.saDeleted", { name }),
}).then((gone) => { if (gone) load(); });

// ------------------------------------------------------------ roles

function rolesTab() {
  const order = ["view", "edit", "admin", "cluster-admin"];
  const roles = [...data.roles].sort((a, b) => {
    const ia = order.indexOf(a.metadata.name), ib = order.indexOf(b.metadata.name);
    return (ia < 0 ? 99 : ia) - (ib < 0 ? 99 : ib) || a.metadata.name.localeCompare(b.metadata.name);
  });
  return h("div", null,
    h("p", { class: "muted", style: { marginTop: 0 } }, t("access.rolesHint")),
    h("div", { class: "cards" }, roles.map((r) => {
      const builtin = r.metadata.labels?.["flotilla.io/builtin"] === "true";
      const holders = data.bindings.filter((b) => b.spec.role === r.metadata.name).flatMap((b) => b.spec.subjects.map((s) => s.name + (b.spec.project ? ` · ${b.spec.project}` : "")));
      return h("div", { class: "card", "data-key": r.metadata.name },
        h("div", { class: "card-head" },
          h("h3", null, icon("shield", 15), roleLabel(r.metadata.name), h("code", { class: "faint small" }, r.metadata.name)),
          builtin ? h("span", { class: "tag" }, t("access.builtin")) : h("span", { class: "tag accent" }, t("access.custom"))),
        h("p", { class: "muted small" }, builtin ? t(`role.${r.metadata.name}.desc`, {}, r.spec.description) : r.spec.description || ""),
        ruleMatrix(r.spec.rules),
        h("div", { class: "faint small", style: { marginTop: "10px" } }, holders.length ? t("access.heldBy", { names: holders.join(", ") }) : t("access.heldByNobody")));
    })),
    h("div", { class: "card" }, h("h3", null, icon("file", 15), t("access.customRole")),
      h("p", { class: "muted" }, t("access.customRoleHint")),
      codeView(`apiVersion: flotilla/v1
kind: Role
metadata:
  name: deployer
spec:
  description: ${t("access.sampleDesc")}
  rules:
    - resources: [deployments, pods, pods/log]
      verbs: [get, list, watch, update]
---
apiVersion: flotilla/v1
kind: RoleBinding
metadata:
  name: ci-deployer
spec:
  role: deployer
  project: shop        # ${t("access.sampleNote")}
  subjects:
    - kind: ServiceAccount
      name: github-actions`)));
}

function ruleMatrix(rules) {
  return h("div", { class: "rule-list" }, rules.map((r) => h("div", { class: "rule" },
    h("div", { class: "rule-res" }, r.resources.map((x) => h("code", null, x === "*" ? t("access.everything") : x))),
    h("div", { class: "rule-verbs" }, (r.verbs.includes("*") ? VERBS : r.verbs).map((v) => h("span", { class: `verb verb-${v}` }, v))))));
}
