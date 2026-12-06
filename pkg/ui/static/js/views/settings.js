// Settings: language, password, connecting other computers, about.
import { get, post } from "../api.js";
import { h, mount, button, busy, toast, confirmDialog, copyBox, infoGrid } from "../dom.js";
import { t, lang, setLang, languages } from "../i18n.js";
import { state } from "../state.js";
import { pageHeader, errorBox } from "./common.js";

export function render(root) {
  const tokenBox = h("div");
  const connectBox = h("div");
  let token = null;

  mount(root,
    pageHeader(t("nav.settings"), null),
    h("div", { class: "grid-2" },
      h("div", null, languageCard(), passwordCard()),
      h("div", null,
        h("div", { class: "card" }, h("h3", null, t("settings.connectTitle")), connectBox),
        h("div", { class: "card" }, h("h3", null, t("settings.tokenTitle")), h("p", { class: "hint" }, t("settings.tokenHint")), tokenBox),
        aboutCard())));

  function drawToken() {
    mount(tokenBox,
      token ? copyBox(token) : button(t("settings.showToken"), (e) => busy(e.currentTarget, loadToken)),
      token ? button(t("settings.regenerate"), (e) => regenerate(e.currentTarget), "small danger") : null);
    drawConnect();
  }
  async function loadToken() {
    token = (await get("/api/auth/token")).token;
    drawToken();
  }
  async function regenerate(btn) {
    const ok = await confirmDialog({ title: t("settings.regenerate"), message: t("settings.regenerateConfirm"), confirmLabel: t("settings.regenerate"), danger: true });
    if (!ok) return;
    await busy(btn, async () => {
      token = (await post("/api/auth/token")).token;
      toast(t("settings.regenerated"));
      drawToken();
    });
  }
  function drawConnect() {
    const info = state.info;
    if (!info.remoteAccess) {
      mount(connectBox,
        h("p", null, t("settings.remoteOff")),
        copyBox("flotilla up --remote"),
        h("p", { class: "hint" }, t("settings.remoteOffHint")));
      return;
    }
    const urls = info.serverURLs?.length ? info.serverURLs : [location.origin];
    mount(connectBox,
      h("p", null, t("settings.connectStep1")),
      h("p", null, t("settings.connectStep2")),
      urls.map((u) => copyBox(`flotilla agent --server ${u} --token ${token || "<TOKEN>"}`)),
      token ? null : h("p", { class: "hint" }, t("settings.connectNeedToken")),
      h("p", { class: "hint" }, t("settings.connectHint")));
  }
  drawToken();
  return {};
}

function languageCard() {
  return h("div", { class: "card" }, h("h3", null, t("settings.language")),
    h("div", { class: "row" }, languages.map(([code, label]) =>
      h("button", { class: `btn ${code === lang() ? "primary" : ""}`, onclick: () => { setLang(code); location.reload(); } }, label))));
}

function passwordCard() {
  const current = h("input", { type: "password", autocomplete: "current-password", required: true });
  const next = h("input", { type: "password", autocomplete: "new-password", required: true });
  const repeat = h("input", { type: "password", autocomplete: "new-password", required: true });
  const errors = h("div");
  const submit = h("button", { class: "btn primary", type: "submit" }, t("settings.changePassword"));
  return h("form", {
    class: "card form",
    onsubmit: async (e) => {
      e.preventDefault();
      mount(errors);
      if (next.value !== repeat.value) return mount(errors, errorBox(t("auth.mismatch")));
      submit.disabled = true;
      try {
        await post("/api/auth/password", { current: current.value, new: next.value });
        current.value = next.value = repeat.value = "";
        toast(t("settings.passwordChanged"));
      } catch (err) {
        mount(errors, errorBox(err.status === 401 ? t("settings.wrongCurrent") : err));
      } finally {
        submit.disabled = false;
      }
    },
  },
    h("h3", null, t("settings.changePassword")),
    h("label", { class: "field" }, h("span", { class: "field-label" }, t("settings.currentPassword")), current),
    h("label", { class: "field" }, h("span", { class: "field-label" }, t("auth.newPassword")), next),
    h("label", { class: "field" }, h("span", { class: "field-label" }, t("auth.repeat")), repeat),
    errors,
    h("div", { class: "form-actions" }, submit),
    h("p", { class: "hint" }, t("settings.forgotHint")));
}

function aboutCard() {
  const i = state.info;
  return h("div", { class: "card" }, h("h3", null, t("settings.about")), infoGrid([
    [t("settings.version"), `${i.version || "?"} (${i.commit || "?"})`],
    [t("settings.system"), `${i.os}/${i.arch}`],
    [t("settings.dataDir"), h("code", null, i.dataDir || "—")],
    [t("settings.cli"), h("code", null, "flotilla get pods")],
  ]), h("p", { class: "hint" }, t("settings.cliHint")));
}
