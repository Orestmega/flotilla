// What the keys of the YAML editor do to its text. Every function takes the
// text with its selection, { text, start, end }, and returns the same with the
// change made, or null when there is nothing to change. No DOM in here, so it
// can be tested with plain Node; js/code.js binds the functions to keys.
import { START, tokenizeLine, inBlockText } from "./yaml.js";

const lineStart = (text, at) => (at > 0 ? text.lastIndexOf("\n", at - 1) + 1 : 0);

// The lines that the selection touches, with their positions. When it ends
// right at the start of a line, as after Shift+Down, that line is not meant.
function selectedLines({ text, start, end }) {
  const until = end > start && text[end - 1] === "\n" ? end - 1 : end;
  const from = lineStart(text, start);
  const next = text.indexOf("\n", until);
  let at = from;
  return text.slice(from, next < 0 ? text.length : next).split("\n").map((line) => {
    const item = { at, line };
    at += line.length + 1;
    return item;
  });
}

// Makes changes [{ at, remove, insert }], given from front to back. The
// selection stays on the same characters; what is put right before the first
// selected one becomes a part of it, so that whole lines stay selected.
function apply({ text, start, end }, edits) {
  if (!edits.length) return null;
  let result = "", done = 0;
  for (const { at, remove = 0, insert = "" } of edits) {
    result += text.slice(done, at) + insert;
    done = at + remove;
  }
  const move = (position, stay) => edits.reduce((p, { at, remove = 0, insert = "" }) => {
    if (at > position || (stay && at === position)) return p;
    return p + insert.length - Math.min(remove, position - at);
  }, position);
  return { text: result + text.slice(done), start: move(start, start < end), end: move(end, false) };
}

/** Tab: up to two spaces at the caret, or all selected lines one level deeper. */
export function indent(sel) {
  if (sel.start === sel.end) {
    const column = sel.start - lineStart(sel.text, sel.start);
    return apply(sel, [{ at: sel.start, insert: " ".repeat(2 - (column % 2)) }]);
  }
  return apply(sel, selectedLines(sel).filter(({ line }) => line.trim()).map(({ at }) => ({ at, insert: "  " })));
}

/** Shift+Tab: the lines of the selection one level back. */
export function outdent(sel) {
  return apply(sel, selectedLines(sel).map(({ at, line }) => ({ at, remove: /^(\t| {0,2})/.exec(line)[0].length })).filter((e) => e.remove));
}

/** Backspace in the indentation of a line: one level back, like Shift+Tab, instead of one space. */
export function backspace(sel) {
  const column = sel.start - lineStart(sel.text, sel.start);
  const head = sel.text.slice(sel.start - column, sel.start);
  if (sel.start !== sel.end || column < 2 || /[^ ]/.test(head)) return null;
  const remove = 2 - (column % 2);
  return apply(sel, [{ at: sel.start - remove, remove }]);
}

/** Ctrl+/: turns the lines of the selection into comments, or back when all of them are. */
export function toggleComment(sel) {
  const lines = selectedLines(sel).filter(({ line }) => line.trim());
  if (!lines.length) return apply(sel, [{ at: sel.start, insert: "# " }]);
  if (lines.every(({ line }) => /^\s*#/.test(line))) {
    return apply(sel, lines.map(({ at, line }) => {
      const mark = line.indexOf("#");
      return { at: at + mark, remove: line[mark + 1] === " " ? 2 : 1 };
    }));
  }
  // All marks in one column, or the comment would hide how the lines belong together.
  const column = Math.min(...lines.map(({ line }) => line.search(/\S/)));
  return apply(sel, lines.map(({ at }) => ({ at: at + column, insert: "# " })));
}

/**
 * Enter: the new line starts where the next key would. That is two columns
 * deeper after "key:", and under the "n" after "- name: http".
 */
export function newline({ text, start, end }) {
  const caret = { text, start, end: start };
  const from = lineStart(text, start);
  const head = text.slice(from, start);
  // In front of the text of a line, Enter moves the line down as it is.
  if (!head.trim()) return apply(caret, [{ at: from, insert: "\n" }, { at: start, remove: end - start }]);

  let state = START;
  for (const line of text.slice(0, from).split("\n").slice(0, -1)) state = tokenizeLine(line, state).state;
  const blanks = /^[ \t]*/.exec(head)[0];
  // Every blank counts in block texts and quotes: keep the indentation, nothing else.
  if (state.quote || inBlockText(head, state)) return apply(caret, [{ at: start, remove: end - start, insert: "\n" + blanks }]);

  const { tokens, state: after } = tokenizeLine(head, state);
  const words = tokens.filter(([type]) => type && type !== "comment");
  const [type, s] = words[words.length - 1] || [];
  const hasNode = !state.flow && words.some(([t, w]) => t === "key" || w === "-");
  const node = hasNode ? Math.max(after.node, blanks.length) : blanks.length; // where the last key of this line starts
  let depth = node;
  if (type === "punct" && "[{".includes(s)) depth = blanks.length + 2;
  else if (!state.flow && ((type === "punct" && /^[:|>]/.test(s)) || (type === "anchor" && s[0] !== "*"))) depth = node + 2; // the value is still to come
  const rest = /^[ \t]*/.exec(text.slice(end))[0].length; // the text after the caret moves to that column too
  return apply(caret, [{ at: start, remove: end - start + rest, insert: "\n" + (depth === blanks.length ? blanks : " ".repeat(depth)) }]);
}

/** replacement(a, b) → { from, to, insert }: the one change that turns the text a into b. */
export function replacement(a, b) {
  const shorter = Math.min(a.length, b.length);
  let from = 0, end = 0;
  while (from < shorter && a[from] === b[from]) from++;
  while (end < shorter - from && a[a.length - 1 - end] === b[b.length - 1 - end]) end++;
  return { from, to: a.length - end, insert: b.slice(from, b.length - end) };
}
