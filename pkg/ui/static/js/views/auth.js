// First-run password setup and login.
import { post } from "../api.js";
import { h, mount } from "../dom.js";
import { t, lang, setLang, languages } from "../i18n.js";

export function renderAuth(root, status, done) {
  const setup = !status.configured;
  const error = h("div", { class: "alert bad hidden" });
  const pw = h("input", { type: "password", autocomplete: setup ? "new-password" : "current-password", required: true, minlength: setup ? status.minPasswordLength : undefined, autofocus: true });
  const pw2 = setup ? h("input", { type: "password", autocomplete: "new-password", required: true }) : null;
  const submit = h("button", { class: "btn primary block", type: "submit" }, setup ? t("auth.create") : t("auth.login"));

  const showError = (msg) => { error.textContent = msg; error.classList.remove("hidden"); };

  const form = h("form", {
    class: "auth-form",
    onsubmit: async (e) => {
      e.preventDefault();
      error.classList.add("hidden");
      if (setup && pw.value !== pw2.value) return showError(t("auth.mismatch"));
      if (setup && pw.value.length < status.minPasswordLength) return showError(t("auth.tooShort", { n: status.minPasswordLength }));
      submit.disabled = true;
      try {
        await post(setup ? "/api/auth/setup" : "/api/auth/login", { password: pw.value });
        done();
      } catch (err) {
        if (err.status === 401) showError(t("auth.wrong"));
        else if (err.status === 429) showError(t("auth.tooMany"));
        else showError(err.message);
      } finally {
        submit.disabled = false;
      }
    },
  },
    h("label", null, setup ? t("auth.newPassword") : t("auth.password"), pw),
    setup ? h("label", null, t("auth.repeat"), pw2) : null,
    error,
    submit);

  const blocked = setup && !status.setupAllowed;
  mount(root, h("div", { class: "auth" },
    h("div", { class: "auth-card" },
      h("div", { class: "auth-brand" }, h("span", { class: "logo" }, "⛵"), "flotilla"),
      h("h2", null, setup ? t("auth.welcome") : t("auth.signIn")),
      h("p", { class: "muted" }, setup ? t("auth.setupHint") : t("auth.loginHint")),
      blocked ? h("div", { class: "alert warn" }, t("auth.setupLocalOnly")) : form,
      h("div", { class: "auth-foot" },
        h("select", { class: "lang", onchange: (e) => { setLang(e.target.value); renderAuth(root, status, done); } },
          languages.map(([code, label]) => h("option", { value: code, selected: code === lang() }, label))),
        !setup ? h("span", { class: "muted small" }, t("auth.forgot")) : null))));
  pw.focus();
}
