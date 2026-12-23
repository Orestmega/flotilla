// Code on screen: YAML with colours and line numbers to read (codeView), two
// versions of it in one text to compare (diffView), and an editor (yamlEditor).
//
// The editor is a plain textarea with transparent text, and under it lies the
// same text in colours. So typing, selecting, input methods, the clipboard and
// undo stay those of the browser, and this module only adds what a textarea
// lacks. Both layers are as large as their text and scroll together inside one
// box: two boxes that scroll would have to follow each other, always a bit late.
import { h, patch, copyButton } from "./dom.js";
import { t } from "./i18n.js";
import { translateServerText } from "./i18n-events.js";
import { icon } from "./icons.js";
import { START, sameState, tokenizeLine, tokenize, check } from "./yaml.js";
import { indent, outdent, backspace, toggleComment, newline, replacement } from "./textedit.js";
import { explain } from "./yamlerrors.js";
import { diffLines, fold } from "./diff.js";

// A line ends with a line break, so that copied lines stay lines.
const codeLine = (tokens) => h("span", { class: "code-line" },
  tokens.map(([type, text]) => (type ? h("span", { class: `tok-${type}` }, text) : text)), "\n");

/**
 * codeView(text) — YAML to read. The numbers of the lines are a column of
 * their own, so that nobody copies them. While the text stays the same,
 * patch() leaves the block alone: a live update neither scrolls it back nor
 * clears a selection in it.
 */
export function codeView(text) {
  const lines = tokenize(text.replace(/\n$/, ""));
  return h("div", { class: "code-view", tabindex: "0", role: "region", "aria-label": "YAML", translate: "no", "data-sig": text },
    h("div", { class: "code-body" },
      h("div", { class: "code-numbers", "aria-hidden": "true" }, lines.map((_, i) => h("span", null, i + 1))),
      h("pre", null, lines.map(codeLine))));
}

/**
 * diffView(before, after) — both texts in one: removed and added lines, with
 * the words marked that differ. What stays the same is folded up until it is
 * clicked, or shown from the start with { all: true }.
 */
export function diffView(before, after, { all = false } = {}) {
  const line = ({ op, text, parts }) => h({ add: "ins", del: "del" }[op] || "span", { class: "code-line" },
    parts ? parts.map((p) => (p.changed ? h("mark", null, p.text) : p.text)) : text, "\n");
  const folded = (rows) => h("button", {
    class: "code-fold", type: "button",
    onclick: (e) => {
      e.currentTarget.closest(".code-view").focus({ preventScroll: true }); // the button is about to go
      e.currentTarget.replaceWith(...rows.map(line));
    },
  }, icon("chevronDown", 13), t("code.unchanged", { n: rows.length }));
  const rows = diffLines(before, after);
  const groups = all ? [{ rows }] : fold(rows);
  return h("div", { class: "code-view diff", tabindex: "0", role: "region", "aria-label": "YAML", translate: "no", "data-sig": before + "\n---\n" + after },
    h("pre", { class: "code-body" }, groups.map((g) => (g.hidden ? folded(g.rows) : g.rows.map(line)))));
}

// ------------------------------------------------------------ editor

const LINT_DELAY = 600; // ms without a key before the text is checked

// With a Cyrillic layout e.key is "і" for the S key, so shortcuts go by the
// place of the key then. Otherwise the letter counts: AZERTY and Dvorak keep
// their letters elsewhere, and the slash key of a German keyboard zooms out.
function keyName(e) {
  if (/^[a-z/-]$/i.test(e.key)) return e.key.toLowerCase();
  return { KeyS: "s", Slash: "/", NumpadDivide: "/" }[e.code] || e.key;
}

/**
 * yamlEditor({ onApply }) → { el, load, value, fail }
 *   el           the node to show
 *   load(text)   the text to start from, or a promise of it; resolves when it is there
 *   value()      the text as it is now
 *   fail(error)  shows why the server refused the text, and marks the lines
 * onApply runs on Ctrl+S and Ctrl+Enter.
 */
export function yamlEditor({ onApply }) {
  let lines = [];      // { text, before, after, el }: before and after are states of the tokenizer
  let refused = [];    // what the server said, { at: the line, edited, message, hint, … }
  let local = null;    // what the check while typing found, the same kind of entry
  let original = "";   // the text that was loaded
  let leaving = false; // Esc was pressed: the next Tab goes to the next field
  let timer = 0;

  const numbers = h("div", { class: "code-numbers", "aria-hidden": "true", onmousedown: (e) => e.preventDefault() });
  const pre = h("pre", { "aria-hidden": "true" });
  const area = h("textarea", {
    "aria-label": t("code.editor"), "aria-describedby": "code-keys",
    wrap: "off", spellcheck: "false", autocapitalize: "off", autocomplete: "off",
    oninput: onInput,
    onkeydown: onKey,
    onselectionchange: () => { mark(); lintSoon(); },
    onfocus: mark,
    onblur: () => { leave(false); mark(); },
  });
  const box = h("div", { class: "code-view", translate: "no" }, h("div", { class: "code-body" }, numbers, pre, area));
  const list = h("div", { class: "code-problems", role: "status" });
  const keys = (names, what) => h("span", null, names.map((name) => [h("kbd", null, name), " "]), t(what));
  const leaveKeys = keys(["Esc", "Tab"], "code.keys.leave");
  const el = h("div", { class: "code-editor" },
    h("div", { class: "code-frame" }, box, list),
    h("div", { class: "code-foot" },
      h("div", { class: "code-keys", id: "code-keys" },
        keys(["Ctrl", "S"], "code.keys.apply"), keys(["Tab"], "code.keys.indent"), keys(["Ctrl", "/"], "code.keys.comment"), leaveKeys),
      copyButton(() => area.value, "small ghost")));

  async function load(text) {
    area.readOnly = true;
    area.placeholder = t("common.loading");
    try {
      area.value = await text;
      original = area.value;
      area.readOnly = false;
    } finally {
      area.placeholder = "";
    }
    render();
    update();
  }

  // ---- the coloured text

  // Only the lines that changed are built anew, and lines below them as long
  // as their colours depend on the change, e.g. on a quote that was opened.
  function render() {
    const texts = area.value.split("\n");
    const shorter = Math.min(lines.length, texts.length);
    let from = 0, same = 0;
    while (from < shorter && lines[from].text === texts[from]) from++;
    while (same < shorter - from && lines[lines.length - 1 - same].text === texts[texts.length - 1 - same]) same++;
    const added = texts.slice(from, texts.length - same).map((text) => ({ text }));
    const removed = lines.splice(from, lines.length - from - same, ...added);
    removed.forEach((line) => line.el.remove());

    let state = from ? lines[from - 1].after : START;
    for (let i = from; i < lines.length; i++) {
      const line = lines[i];
      if (line.el && sameState(line.before, state)) break;
      const { tokens, state: after } = tokenizeLine(line.text, state);
      const fresh = codeLine(tokens);
      if (line.el) line.el.replaceWith(fresh);
      else pre.insertBefore(fresh, pre.children[i] || null);
      Object.assign(line, { before: state, after, el: fresh });
      state = after;
    }
    while (numbers.childElementCount < lines.length) numbers.append(h("span", null, numbers.childElementCount + 1));
    while (numbers.childElementCount > lines.length) numbers.lastChild.remove();

    // A problem moves along with its line. When that line itself is edited, it
    // may be solved: what the server said stays readable, but is not marked.
    if (removed.includes(local?.at)) local = null;
    for (const p of refused) {
      const i = removed.indexOf(p.at);
      if (i >= 0) Object.assign(p, { at: added[i], edited: true });
    }
  }

  // The place of the caret, or of the end that moves when text is selected.
  function caret() {
    const above = area.value.slice(0, area.selectionDirection === "backward" ? area.selectionStart : area.selectionEnd).split("\n");
    return { n: above.length - 1, column: above[above.length - 1].length };
  }

  // Scrolls to the caret. The browser cannot do that alone: it does so before
  // the box has grown with the text, and does not know that numbers cover it.
  function reveal() {
    const { n, column } = caret();
    const line = lines[n].el;
    line.scrollIntoView({ block: "nearest", inline: "nearest" });
    const walker = document.createTreeWalker(line, NodeFilter.SHOW_TEXT);
    let node = walker.nextNode(), rest = column;
    for (; rest > node.length; node = walker.nextNode()) rest -= node.length;
    const range = document.createRange();
    range.setStart(line, 0);
    range.setEnd(node, rest);
    const x = column ? range.getBoundingClientRect().right : -Infinity;
    const { left } = box.getBoundingClientRect();
    const from = left + numbers.offsetWidth + 24, to = left + box.clientWidth - 24;
    if (x < from) box.scrollLeft -= from - x;
    else if (x > to) box.scrollLeft += x - to;
  }

  // ---- typing

  function onInput() {
    render();
    update();
    reveal();
    lintSoon();
    window.addEventListener("beforeunload", guard);
  }

  // Closing or reloading the browser tab would lose the changes without a word.
  // The listener is there only while an edited text is on screen.
  function guard(e) {
    if (!el.isConnected) window.removeEventListener("beforeunload", guard);
    else if (area.value !== original) e.preventDefault();
  }

  function leave(on) {
    leaving = on;
    leaveKeys.classList.toggle("active", on);
  }

  function onKey(e) {
    if (e.isComposing) return;
    const key = keyName(e);
    const ctrl = (e.ctrlKey || e.metaKey) && !e.altKey; // Ctrl+Alt is AltGr, which types characters
    const plain = !e.ctrlKey && !e.metaKey && !e.altKey;
    if (ctrl && (key === "s" || key === "Enter")) {
      e.preventDefault();
      if (!e.repeat && !area.readOnly) onApply();
    } else if (area.readOnly) return;
    else if (ctrl && key === "/") edit(e, toggleComment);
    else if (plain && key === "Tab" && !leaving) edit(e, e.shiftKey ? outdent : indent);
    else if (plain && key === "Enter") edit(e, newline);
    else if (plain && key === "Backspace") edit(e, backspace);
    else if (/^(Arrow|Home|End|Page)/.test(key)) requestAnimationFrame(() => reveal()); // once the caret has moved
    if (key !== "Shift") leave(key === "Escape");
  }

  // Lets a function of textedit.js do what the key e would do. The change is
  // made the way typing makes it, because only so it can be undone with Ctrl+Z.
  function edit(e, action) {
    const next = action({ text: area.value, start: area.selectionStart, end: area.selectionEnd });
    if (next || e.key !== "Backspace") e.preventDefault();
    if (!next) return;
    const { from, to, insert } = replacement(area.value, next.text);
    area.setSelectionRange(from, to);
    const done = insert ? document.execCommand("insertText", false, insert) : document.execCommand("delete");
    if (!done) {
      area.setRangeText(insert, from, to);
      onInput();
    }
    area.setSelectionRange(next.start, next.end);
    mark();
    reveal();
  }

  // ---- problems

  function lintSoon() {
    clearTimeout(timer);
    timer = setTimeout(lint, LINT_DELAY);
  }

  // Shows mistakes that no YAML may have, but not in the line that is being
  // typed: it is not finished yet.
  function lint() {
    const found = check(area.value);
    const at = found && lines[found.line];
    const typing = at && document.activeElement === area && lines[caret().n] === at;
    if (typing && local?.at === at) return; // it was shown before the caret came here
    const known = refused.some((p) => p.at === at && !p.edited);
    local = at && !typing && !known ? { at, hint: found.problem } : null;
    update();
  }

  function fail(error) {
    refused = explain(area.value, error).map((p) => ({ ...p, at: lines[p.line] }));
    refused.sort((a, b) => Boolean(a.action) - Boolean(b.action)); // what went well comes last
    local = null;
    update();
    list.scrollIntoView({ block: "nearest" });
    const first = refused.find((p) => p.at);
    if (first) jump(lines.indexOf(first.at));
  }

  function jump(n) {
    const start = lines.slice(0, n).reduce((sum, line) => sum + line.text.length + 1, lines[n].text.search(/\S|$/));
    area.focus({ preventScroll: true });
    area.setSelectionRange(start, start);
    mark();
    box.scrollTop = lines[n].el.offsetTop - box.clientHeight / 2;
    reveal();
  }

  const problems = () => (local ? [local, ...refused] : refused);

  // Marks the line of the caret and the lines with problems.
  function mark() {
    for (const e of box.querySelectorAll(".current, .bad")) e.classList.remove("current", "bad");
    const put = (n, name) => [numbers, pre].forEach((column) => column.children[n]?.classList.add(name));
    if (document.activeElement === area && area.selectionStart === area.selectionEnd) put(caret().n, "current");
    for (const p of problems()) if (!p.edited) put(lines.indexOf(p.at), "bad");
  }

  // patch() changes only what is different. Otherwise a screen reader would
  // read out the whole list after every key.
  function update() {
    area.setAttribute("aria-invalid", String(problems().some((p) => !p.edited && !p.action)));
    patch(list, problems().map((p) => {
      const n = lines.indexOf(p.at);
      const message = p.hint ? p.message : translateServerText(p.message); // below a hint, the server speaks for itself
      const said = [p.object, p.action ? t("form.result." + p.action) : message].filter(Boolean).join(": ");
      return h("div", { class: `code-problem ${p.action ? "fine" : p.edited ? "edited" : ""}` },
        n >= 0 ? h("button", { type: "button", onclick: () => jump(n) }, t("code.line", { n: n + 1 })) : icon(p.action ? "check" : "alert", 14),
        h("div", null,
          p.hint ? t("code.hint." + p.hint, p.vars) : said,
          p.hint && said ? h("div", { class: "said" }, t("code.said", { message: said })) : null));
    }));
    mark();
  }

  return { el, load, value: () => area.value, fail };
}
