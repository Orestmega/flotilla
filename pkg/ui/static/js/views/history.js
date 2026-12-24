// The version history of an app: what each version has changed, and the way
// back to one of them.
import { post, enc } from "../api.js";
import { h, age, dateTime, pill, iconButton, confirmDialog, busy, toast, joinCommand, allow } from "../dom.js";
import { icon } from "../icons.js";
import { t, fmtDuration } from "../i18n.js";
import { changeNote } from "../i18n-events.js";
import { appReplicaSets, appStatus, revision, projOf } from "../state.js";
import { codeView, diffView } from "../code.js";
import { predecessor, broughtBack, diffTemplates, templateYAML, excerpt } from "../diff.js";

const NOTE = "flotilla.io/change-cause";
const SHOWN = 6; // changes of one version
const LONG = 90; // characters of a single value
const TIP = 300; // and of one in a tooltip

/** The history tab: a line of versions, newest first, each with its changes. */
export function historyTab(d) {
  const versions = appReplicaSets(d).map((rs) => ({
    rs, uid: rs.metadata.uid, rev: revision(rs), template: rs.spec.template,
    created: Date.parse(rs.metadata.creationTimestamp), note: rs.metadata.annotations?.[NOTE],
  }));
  const fails = ["stuck", "down"].includes(appStatus(d)); // then the current version is no good
  return h("div", { class: "card" },
    h("p", { class: "muted", style: { margin: 0 } }, t("apps.historyHint")),
    h("ol", { class: "versions" }, versions.map((v) => {
      const before = predecessor(versions, v);
      const current = v.rev === d.status.revision;
      const back = broughtBack(versions, v);
      // A restart takes over the note of the version before: it says nothing about this one.
      const note = v.note === before?.note ? "" : changeNote(v.note);
      const commit = v.template.spec.source?.git?.commit?.slice(0, 7);
      return h("li", { class: current && fails && "fails", "data-key": v.uid, "aria-current": current && "true" },
        h("div", { class: "version-head" },
          h("div", { class: "version-title" }, [
            h("b", null, `v${v.rev}`),
            current && pill(t("apps.current"), fails ? "warn plain" : "ok plain"),
            back && h("span", { class: "tag" }, icon("undo", 11), t("history.broughtBack")),
            note && h("span", { class: "version-note" }, note),
            commit && !note?.includes(commit) && h("span", { class: "tag mono" }, icon("git", 11), commit),
            h("span", { class: "version-age", title: dateTime(v.created) }, back ? t("history.created", { age: age(v.created) }) : age(v.created)),
          ].filter(Boolean).map((part) => [part, " "])),
          current || !allow("update", "deployments", projOf(d)) ? null
            : iconButton("undo", t("apps.rollback"), (e) => rollback(e.currentTarget, d, v, versions), "small")),
        versionBody(v, before));
    })));
}

// The settings of a version never change, only its number does. So this part
// has a signature: live updates leave it alone, with all that was opened in it.
function versionBody(v, before) {
  const between = before && before.rev !== v.rev - 1; // not simply with the version before
  return h("div", { class: "version-body", "data-sig": `${v.uid} ${before?.uid} ${between ? before.rev : ""}` },
    before ? changeList(diffTemplates(before.template, v.template), between ? t("history.comparedWith", { n: before.rev }) : null)
      : h("p", { class: "muted" }, t(v.rev === 1 ? "history.first" : "history.forgotten")),
    disclosure(t("history.settings"), () => (before
      ? diffView(templateYAML(before.template), templateYAML(v.template), { all: true })
      : codeView(templateYAML(v.template)))));
}

async function rollback(btn, d, { rev, template }, versions) {
  const name = d.metadata.name;
  const now = d.spec.template;
  const changes = diffTemplates(now, template).filter((c) => c.op !== "restart");
  const ok = await confirmDialog({
    title: t("apps.rollback"),
    message: t(d.spec.strategy?.type === "Recreate" ? "history.rollbackRecreate" : "apps.rollbackConfirm", { name, rev }),
    confirmLabel: t("apps.rollback"),
    extra: h("div", { class: "rollback" },
      changes.length ? [
        changeList(changes, t("history.willChange", { n: d.status.revision }), Infinity),
        disclosure(t("history.exact"), () => diffView(templateYAML(now), templateYAML(template))),
      ] : h("p", null, t("history.sameAsNow")),
      h("p", { class: "hint" }, t("history.becomes", { rev, next: Math.max(...versions.map((v) => v.rev)) + 1 }))),
  });
  if (!ok) return;
  await busy(btn, async () => {
    await post(`/api/v1/deployments/${enc(name)}/rollback`, { toRevision: rev });
    toast(t("apps.rollingBack", { rev }));
  });
}

// A part that is built when it is opened.
function disclosure(label, build) {
  const button = h("button", {
    class: "disclosure", type: "button", "aria-expanded": "false",
    onclick: () => {
      const open = button.getAttribute("aria-expanded") === "true";
      button.setAttribute("aria-expanded", String(!open));
      if (open) button.nextSibling.remove();
      else button.after(build());
    },
  }, icon("chevronRight", 13), label);
  return button;
}

// ------------------------------------------------------------ changes in words

// A list of changes from diffTemplates(), with an optional line above it. Of
// more than max changes, the others are shown on a click.
function changeList(changes, title, max = SHOWN) {
  // A restart is only worth mentioning when nothing else has changed.
  const settings = changes.filter((c) => c.op !== "restart");
  const lines = (settings.length ? settings : changes).map(changeLine);
  const rest = lines.splice(lines.length > max + 1 ? max : lines.length);
  const more = rest.length ? h("li", null, h("button", {
    class: "disclosure", type: "button",
    onclick: () => { more.replaceWith(...rest); list.focus(); },
  }, icon("chevronDown", 13), t("history.showAll", { n: max + rest.length }))) : null;
  const list = h("ul", { class: "changes", tabindex: "-1" }, lines, more);
  return [
    title ? h("p", { class: "muted" }, title) : null,
    changes.length ? list : h("p", { class: "muted" }, t("history.same")),
  ];
}

const SIGNS = { add: "plus", remove: "minus", restart: "refresh" };

function changeLine(c) {
  return h("li", { class: `change ${c.op}` },
    h("span", { class: "change-sign" }, SIGNS[c.op] && icon(SIGNS[c.op], 13)), // odd, so that the lines hit whole pixels
    h("span", null, settingName(c)),
    values(c));
}

const code = (text) => h("span", { class: "mono" }, text);
const isCheck = (what) => what === "readiness" || what === "liveness";

// The names are the ones that the audit log uses, see `fields` in i18n-events.js.
function settingName({ op, what, name, from, to }) {
  if (what === "env") return code(name);
  if (what === "command") return name ? code(name) : t(op === "change" ? "change.command" : "change.argument");
  if (what === "other") return name ? code(name) : t("change.small");
  if (what === "envFrom") return t((from || to).secret ? "change.envFromSecret" : "change.envFromConfig");
  if (isCheck(what) && name) return `${t("change." + what)}: ${t("change." + name)}`;
  return t("change." + what, { name });
}

// "1.4.0 → 1.5.0", or the one value that was added or removed.
function values(c) {
  // A password that has moved into a secret is not shown one last time.
  const isPassword = (v, other) => typeof v === "string" && other?.secret;
  const from = isPassword(c.from, c.to) ? { text: "•••" } : valueOf(c, c.from);
  const to = isPassword(c.to, c.from) ? { text: "•••" } : valueOf(c, c.to);
  if (!from && !to) return null; // the name says it all, e.g. "only restarted"

  const whole = [from?.text, to?.text];
  const short = from && to ? excerpt(...whole) : whole.map((s) => cut(s, LONG));
  const part = (tag, v, text) => v && h(tag, { class: v.typed && "mono" }, text);
  return h("span", { title: short.some((s, i) => s !== whole[i]) ? whole.filter(Boolean).map((s) => cut(s, TIP)).join(" → ") : null },
    part("del", from, short[0]), from && to && h("span", { class: "faint" }, " → "), part("ins", to, short[1]));
}

const cut = (s, max) => (s?.length > max ? s.slice(0, max) + "…" : s);
const lower = (s) => s.charAt(0).toLowerCase() + s.slice(1);

// A value of diffTemplates() as { text }, with typed: true for what somebody
// wrote themselves. That is shown as code, our own words are not.
function valueOf({ what, name }, v) {
  if (v === undefined || what === "restart") return undefined;
  const typed = (text) => ({ text: String(text) || '""', typed: true });
  if (what === "envFrom") return typed((v.secret || v.config) + (name ? ` (${name}*)` : ""));
  if (v.secret) return { text: t("form.volSecret", { name: v.secret }) };
  if (v.config) return { text: t("form.volConfig", { name: v.config }) };
  if (v.volume) return { text: [lower(t("form.vol." + v.volume)), v.value].filter(Boolean).join(" ") };
  if (v.check) {
    const how = { http: () => `HTTP GET ${v.value}`, tcp: () => lower(t("form.healthTcp")), exec: () => t("form.healthExec", { cmd: joinCommand(v.value) }) };
    return { text: how[v.check]() + (v.port ? ` (${v.port})` : "") };
  }
  if (what === "restartPolicy") return { text: lower(t("form.restart." + v)) };
  if (what === "poll" || what === "gracePeriod" || (isCheck(what) && name.endsWith("Seconds"))) return { text: fmtDuration(v) };
  if (what === "port" && !v) return { text: t("change.anyPort") };
  if (what === "command") return typed(joinCommand(v));
  return typed(what === "commit" ? v.slice(0, 7) : v);
}
