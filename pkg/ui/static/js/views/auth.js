// Sign-in, first-run account setup, new password after a reset, and joining
// through an invite link.
import { get, post } from "../api.js";
import { h, mount } from "../dom.js";
import { shipLoader } from "../icons.js";
import { t, lang, setLang, languages } from "../i18n.js";

/**
 * followMouse moves the sign-in page's spotlight, dot grid, top glow and
 * card border highlight with the cursor (CSS variables, one update per frame).
 */
function followMouse(page) {
  let frame = 0, x = 0, y = 0;
  const apply = () => {
    frame = 0;
    const r = page.getBoundingClientRect();
    page.style.setProperty("--mx", `${x - r.left}px`);
    page.style.setProperty("--my", `${y - r.top}px`);
    page.style.setProperty("--top", `${50 + ((x - r.left) / r.width - 0.5) * 30}%`); // the top glow leans toward the cursor
    page.style.setProperty("--glow", "1");
    const card = page.querySelector(".auth-card");
    if (card) {
      const c = card.getBoundingClientRect();
      card.style.setProperty("--cx", `${x - c.left}px`);
      card.style.setProperty("--cy", `${y - c.top}px`);
    }
  };
  page.addEventListener("pointermove", (e) => {
    x = e.clientX;
    y = e.clientY;
    if (!frame) frame = requestAnimationFrame(apply);
  });
  page.addEventListener("pointerleave", () => {
    page.style.setProperty("--glow", "0");
    page.style.setProperty("--top", "50%");
  });
  return page;
}

function authCard(root, rerender, title, hint, body, foot) {
  mount(root, followMouse(h("div", { class: "auth" },
    h("div", { class: "auth-card" },
      shipLoader(),
      h("h2", null, title),
      hint ? h("p", { class: "muted" }, hint) : null,
      body,
      h("div", { class: "auth-foot" },
        h("select", { class: "compact", "aria-label": t("settings.language"), onchange: (e) => { setLang(e.target.value); rerender(); } },
          languages.map(([code, label]) => h("option", { value: code, selected: code === lang() }, label))),
        foot ? h("span", { class: "faint small" }, foot) : null)))));
}

function errorText(err) {
  if (err.status === 401) return t("auth.wrong");
  if (err.status === 429) return t("auth.tooMany");
  if (err.reason === "Disabled") return t("auth.disabled");
  if (err.reason === "BadName") return t("auth.badName");
  if (err.reason === "AlreadyExists") return t("auth.nameTaken");
  if (err.reason === "InviteInvalid") return t("join.invalid");
  return err.message;
}

/**
 * credentialsForm builds the user name / password form shared by every
 * screen. fixedUser shows the name read-only; newPassword asks twice.
 */
function credentialsForm({ fixedUser, newPassword, minLength, submitLabel, onSubmit }) {
  const error = h("div", { class: "alert bad hidden" });
  const user = h("input", {
    type: "text", autocomplete: "username", required: true, value: fixedUser || "", readOnly: Boolean(fixedUser),
    autocapitalize: "none", spellcheck: "false", placeholder: newPassword ? "olena" : "",
  });
  const pw = h("input", { type: "password", autocomplete: newPassword ? "new-password" : "current-password", required: true });
  const pw2 = newPassword ? h("input", { type: "password", autocomplete: "new-password", required: true }) : null;
  const submit = h("button", { class: "btn primary block", type: "submit" }, submitLabel);
  const showError = (msg) => { error.textContent = msg; error.classList.remove("hidden"); };
  const form = h("form", {
    class: "auth-form",
    onsubmit: async (e) => {
      e.preventDefault();
      error.classList.add("hidden");
      if (newPassword && pw.value !== pw2.value) return showError(t("auth.mismatch"));
      if (newPassword && pw.value.length < minLength) return showError(t("auth.tooShort", { n: minLength }));
      submit.disabled = true;
      try {
        await onSubmit(user.value.trim().toLowerCase(), pw.value);
      } catch (err) {
        showError(errorText(err));
      } finally {
        submit.disabled = false;
      }
    },
  },
    h("label", null, t("auth.username"), user),
    newPassword && !fixedUser ? h("span", { class: "hint" }, t("auth.usernameHint")) : null,
    h("label", null, newPassword ? t("auth.newPassword") : t("auth.password"), pw),
    newPassword ? h("label", null, t("auth.repeat"), pw2) : null,
    error,
    submit);
  setTimeout(() => (fixedUser ? pw : user).focus(), 0);
  return form;
}

/** renderAuth shows sign-in, first-run setup or the post-reset password screen. */
export function renderAuth(root, status, done) {
  const rerender = () => renderAuth(root, status, done);
  if (status.configured) {
    authCard(root, rerender, t("auth.signIn"), t("auth.loginHint"),
      credentialsForm({
        submitLabel: t("auth.login"),
        onSubmit: async (username, password) => { await post("/api/auth/login", { username, password }); done(); },
      }), t("auth.forgot"));
    return;
  }
  const reset = status.setupUser; // a password was reset with "flotilla reset-password"
  const title = reset ? t("auth.resetTitle") : t("auth.welcome");
  const hint = reset ? t("auth.resetHint", { name: reset }) : t("auth.setupHint");
  const body = status.setupAllowed
    ? credentialsForm({
      fixedUser: reset, newPassword: true, minLength: status.minPasswordLength,
      submitLabel: reset ? t("auth.savePassword") : t("auth.create"),
      onSubmit: async (username, password) => { await post("/api/auth/setup", { username, password }); done(); },
    })
    : h("div", { class: "alert warn" }, t("auth.setupLocalOnly"));
  authCard(root, rerender, title, hint, body);
}

/** renderJoin lets someone with an invite link create their account. */
export async function renderJoin(root, token, done) {
  const rerender = () => renderJoin(root, token, done);
  let invite;
  try {
    invite = await get(`/api/auth/invites/lookup?token=${encodeURIComponent(token)}`);
  } catch (err) {
    authCard(root, rerender, t("join.title"), null,
      h("div", null, h("div", { class: "alert bad" }, errorText(err)), h("a", { class: "btn block", href: "#/" }, t("join.toLogin"))));
    return;
  }
  const where = invite.project ? t("join.inProject", { project: invite.project }) : t("join.inCluster");
  authCard(root, rerender, t("join.title"), t("join.hint", { role: t(`role.${invite.role}`, {}, invite.role), where }),
    credentialsForm({
      newPassword: true, minLength: invite.minPasswordLength, submitLabel: t("join.create"),
      onSubmit: async (username, password) => {
        await post("/api/auth/join", { token, username, password });
        location.hash = "#/";
        done();
      },
    }), t("join.expires", { date: new Date(invite.expires).toLocaleString() }));
}
