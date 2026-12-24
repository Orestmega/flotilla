// A small YAML reader for the dashboard: colours for the editor, an outline of
// all keys (so a server message about "spec.replicas" can be shown at the right
// line) and a check for broken indentation. It works line by line and never
// fails, because half-typed YAML is the normal state of an editor; whether a
// manifest is valid is decided by the server alone. No DOM in here, so all of
// it can be tested with plain Node.

// ------------------------------------------------------------ tokens

/**
 * What a line has to know about the lines before it:
 *   flow    brackets that are still open, e.g. "[{"
 *   quote   the quote character of a text that goes on in the next line
 *   min     > 0 inside a block text (after "|" or ">"): where it may start
 *   indent  the column of that text; 0 until its first line is known
 *   node    the column of the key or "- " that the last value belongs to
 *   open    an unquoted text goes on if the next line is indented deeper than that
 */
export const START = Object.freeze({ flow: "", quote: "", min: 0, indent: 0, node: -1, open: false });

export const sameState = (a, b) => Object.keys(START).every((k) => a[k] === b[k]);

// The server splits a manifest at these lines before it reads any YAML. A line
// with a value, such as "--- text", is not one of them.
const SEPARATOR = /^---(?:[\t ]+#.*)?[\t\f\r ]*$/;
const NULLS = /^(~|null|Null|NULL)$/;
// YAML 1.1, as the server reads it: "yes", "on" and even "y" are booleans.
const BOOLS = /^(y|Y|yes|Yes|YES|true|True|TRUE|on|On|ON|n|N|no|No|NO|false|False|FALSE|off|Off|OFF)$/;
const NUMBERS = /^([-+]?(0b[01_]+|0o[0-7_]+|0x[\da-fA-F_]+|\d[\d_]*|(\.\d+|\d+(\.\d*)?)([eE][-+]?\d+)?|\.(inf|Inf|INF))|\.(nan|NaN|NAN))$/;
// flotilla fills in $(NAME) in commands and variables; $$(NAME) is an escape.
const REFERENCE = /\$?\$\([A-Za-z_][\w.-]*\)/g;
const OPENER = { "]": "[", "}": "{" };

/** The type of an unquoted value: "number", "bool", "null" or "text". */
export function plainType(s) {
  if (NUMBERS.test(s)) return "number";
  if (BOOLS.test(s)) return "bool";
  return NULLS.test(s) ? "null" : "text";
}

const isBlank = (c) => c === " " || c === "\t";
// "-", "?" and ":" only have a meaning when a blank or the line's end follows.
const endsAt = (line, i) => i >= line.length || isBlank(line[i]);

// The index after the closing quote, or -1 when the text goes on in the next line.
function closingQuote(line, from, quote) {
  for (let i = from; i < line.length; i++) {
    if (quote === '"' && line[i] === "\\") i++;
    else if (line[i] === quote) {
      if (quote === "'" && line[i + 1] === "'") i++; // '' stands for one quote
      else return i + 1;
    }
  }
  return -1;
}

/** Does this line belong to the block text ("|" or ">") an earlier line has opened? */
export function inBlockText(line, state) {
  const column = line.search(/[^ ]/);
  return state.min > 0 && (column < 0 || column >= (state.indent || state.min));
}

/**
 * tokenizeLine("replicas: 2") → { tokens: [["key", "replicas"], ["punct", ":"],
 * ["", " "], ["number", "2"]], state } with the state for the next line.
 *
 * The texts of all tokens joined are exactly the line. Types: key, string
 * (quoted or block text), plain (unquoted text), number, const (true, null …),
 * var ($(PORT)), punct, comment, anchor (&x, *x, !tag), marker (---), "" (blanks).
 */
export function tokenizeLine(line, state = START) {
  const tokens = [];
  let { flow, quote, min, indent, node, open } = state;
  let anchor = -1; // "&x key: value": the key counts as starting at the anchor
  let i = 0;

  const add = (type, end) => {
    if (end > i) tokens.push([type, line.slice(i, end)]);
    i = end;
  };
  const addText = (type, end) => {
    const from = i;
    for (const m of line.slice(from, end).matchAll(REFERENCE)) {
      if (m[0].startsWith("$$")) continue;
      add(type, from + m.index);
      add("var", from + m.index + m[0].length);
    }
    add(type, end);
  };
  const addKey = (end) => {
    if (!flow) node = anchor < 0 ? i : anchor;
    anchor = -1;
    open = false;
    add("key", end);
  };
  // An unquoted text, number or constant, or the key it turns out to be.
  const addPlain = (goesOn) => {
    let end = i + 1;
    while (end < line.length) {
      if (line[end] === ":" && endsAt(line, end + 1)) break;
      if (line[end] === "#" && isBlank(line[end - 1])) break;
      if (flow && ",[]{}".includes(line[end])) break;
      end++;
    }
    const isKey = line[end] === ":";
    while (isBlank(line[end - 1])) end--;
    if (isKey) return addKey(end);
    const type = goesOn ? "text" : plainType(line.slice(i, end));
    open = !flow;
    if (type === "text") addText("plain", end);
    else add(type === "number" ? "number" : "const", end);
  };
  const addQuoted = (from) => {
    const end = closingQuote(line, from, quote);
    if (end < 0) return addText("string", line.length);
    quote = "";
    let next = end;
    while (isBlank(line[next])) next++;
    if (line[next] === ":" && (flow || endsAt(line, next + 1))) addKey(end);
    else addText("string", end);
  };

  if (SEPARATOR.test(line)) {
    const comment = line.indexOf("#");
    add("marker", 3);
    add("", comment < 0 ? line.length : comment);
    add("comment", line.length);
    return { tokens, state: START };
  }
  if (inBlockText(line, state)) {
    const column = line.search(/[^ ]/);
    add("", column < 0 ? line.length : column);
    addText("string", line.length);
    return { tokens, state: { ...state, indent: indent || Math.max(column, 0) } };
  }
  min = indent = 0;
  const start = line.search(/[^ \t]/);
  if (start < 0) {
    add("", line.length);
    return { tokens, state: { flow, quote, min, indent, node, open } };
  }
  const goesOn = open && start > node && line[start] !== "#";
  open = false;
  if (/^(---|\.\.\.)([ \t]|$)/.test(line)) {
    ({ flow, quote, node } = START);
    add("marker", 3);
  } else if (goesOn) {
    // Whatever this line starts with, it is a part of the text above. The
    // server writes long commands like this.
    add("", start);
    addPlain(true);
  } else if (quote) addQuoted(0);

  while (i < line.length) {
    const c = line[i];
    if (isBlank(c)) {
      let end = i;
      while (isBlank(line[end])) end++;
      add("", end);
    } else if (c === "#") {
      open = false;
      add("comment", line.length);
    } else if (c === '"' || c === "'") {
      quote = c;
      addQuoted(i + 1);
    } else if (c === "[" || c === "{") {
      flow += c;
      add("punct", i + 1);
    } else if (c === "]" || c === "}") {
      const open = flow.lastIndexOf(OPENER[c]);
      if (open >= 0) flow = flow.slice(0, open); // a stray bracket closes nothing
      add("punct", i + 1);
    } else if (c === "," || (c === ":" && flow) || ("-?:".includes(c) && endsAt(line, i + 1))) {
      if (c === "-" && !flow) {
        node = i;
        anchor = -1;
      }
      add("punct", i + 1);
    } else if (c === "&" || c === "*" || c === "!") {
      let end = i + 1;
      while (!endsAt(line, end) && !(flow && ",[]{}".includes(line[end]))) end++;
      if (c !== "*" && anchor < 0) anchor = i;
      add("anchor", end);
    } else if ((c === "|" || c === ">") && !flow) {
      // The text has to be indented deeper than its key; "|2" says by how much.
      const header = /^.[-+\d]*/.exec(line.slice(i))[0];
      const given = Number(header.replace(/\D/g, ""));
      min = Math.max(node, 0) + 1;
      indent = given && Math.max(node, 0) + given;
      add("punct", i + header.length);
    } else if (c === "%" && i === 0) {
      add("marker", line.length);
    } else {
      addPlain(false);
    }
  }
  return { tokens, state: { flow, quote, min, indent, node, open } };
}

/** tokenize(text) → the tokens of every line. */
export function tokenize(text) {
  let state = START;
  return text.split("\n").map((line) => {
    const r = tokenizeLine(line, state);
    state = r.state;
    return r.tokens;
  });
}

// ------------------------------------------------------------ structure

/**
 * documents(text) → [{ start, first, end }] in the order in which the server
 * counts them. "line 3" in a message about a document is the line start + 2 of
 * the whole text (counted from 0); first is its first line with content, or -1,
 * and end the line after its last one.
 */
export function documents(text) {
  const lines = text.split("\n");
  const docs = [{ start: 0, first: -1, end: lines.length }];
  lines.forEach((line, n) => {
    const doc = docs[docs.length - 1];
    if (SEPARATOR.test(line)) {
      // The server's separator also swallows the empty lines that follow it.
      let start = n;
      while (start + 1 < lines.length && /^[\t\f\r ]*$/.test(lines[start + 1])) start++;
      doc.end = n;
      docs.push({ start, first: -1, end: lines.length });
    } else if (doc.first < 0 && /^\s*[^\s#]/.test(line)) {
      doc.first = n;
    }
  });
  return docs;
}

// The tokens of a line that mean something, with their columns.
function wordsOf(tokens) {
  let end = 0;
  return tokens.map(([type, s]) => ({ type, s, column: (end += s.length) - s.length }))
    .filter((w) => w.type !== "" && w.type !== "comment");
}

const last = (list) => list[list.length - 1];

function unquote(s) {
  if (s.length < 2 || s[0] !== s[s.length - 1]) return s;
  if (s[0] === "'") return s.slice(1, -1).replaceAll("''", "'");
  if (s[0] !== '"') return s;
  try { return JSON.parse(s); } catch { return s.slice(1, -1); }
}

/**
 * outline(text) → an entry for every key and every list item:
 *   doc    the number of its document, counted from 1 like the server does
 *   path   ["spec", "ports", 0, "name"]
 *   line   counted from 0
 *   type   map, list, text, number, bool, null, alias, or "" without a value
 *   value  a text, number … as it is written, without quotes
 */
export function outline(text) {
  const entries = [];
  let state = START;
  let count = 1; // documents so far
  let doc;       // the number of this one, -1 if the server does not read it
  let blocks;    // open lists and maps in block style, outermost first
  let flows;     // open lists and maps in brackets

  const startDocument = (number) => {
    doc = number;
    blocks = [{ column: -1, entry: { path: [], type: "" } }]; // the document itself
    flows = [];
  };
  const level = (parent, list, extra) => {
    parent.type ||= list ? "list" : "map";
    return { list, path: parent.path, items: 0, entry: null, ...extra };
  };
  const add = (to, step, line) => {
    to.entry = { doc, path: [...to.path, step], line, type: "", value: "" };
    entries.push(to.entry);
  };
  // The list or map in block style that starts, or goes on, in this column.
  const blockAt = (column, list) => {
    while (last(blocks).column > column) blocks.pop();
    // A list may share the column of its key; the next key ends it.
    if (last(blocks).column === column && last(blocks).list && !list) blocks.pop();
    if (last(blocks).column !== column || last(blocks).list !== list) blocks.push(level(last(blocks).entry, list, { column }));
    return last(blocks);
  };
  // The key or item to which a value at this place belongs.
  const owner = (line) => {
    const flow = last(flows);
    if (!flow) return last(blocks).entry;
    if (!flow.entry) add(flow, flow.list ? flow.items++ : "", line);
    return flow.entry;
  };

  startDocument(count);
  text.split("\n").forEach((line, n) => {
    const before = state;
    const { tokens, state: after } = tokenizeLine(line, before);
    state = after;
    if (SEPARATOR.test(line)) return startDocument(++count);
    if (inBlockText(line, before)) return;

    let anchor = -1; // "&x key: value": the key counts as starting at the anchor
    let end = -1;    // where the last text ended, to join the tokens of one text
    for (const { type, s, column } of wordsOf(tokens)) {
      const flow = last(flows);
      if (type === "key") {
        add(flow || blockAt(anchor < 0 ? column : anchor, false), unquote(s), n);
        anchor = -1;
      } else if (type === "anchor") {
        if (s[0] === "*") Object.assign(owner(n), { type: "alias", value: s });
        else if (anchor < 0) anchor = column;
      } else if (type === "marker") {
        // "--- text" starts a new YAML document, but the server does not
        // split the manifest there and only reads the first one of the two.
        if (blocks[0].entry.type) startDocument(-1);
      } else if (type !== "punct") {
        const e = owner(n);
        if (end === column) e.value += s;
        else if (!e.type) Object.assign(e, { type: type === "number" || type === "const" ? plainType(s) : "text", value: s });
        else continue; // the rest of a text from the line above
        end = column + s.length;
      } else if (s === "[" || s === "{") {
        flows.push(level(owner(n), s === "[", { bracket: s }));
      } else if (OPENER[s]) {
        const open = flows.map((f) => f.bracket).lastIndexOf(OPENER[s]);
        if (open >= 0) flows.length = open;
      } else if (flow) {
        if (s === ",") flow.entry = null;
      } else if (s === "-") {
        const list = blockAt(column, true);
        add(list, list.items++, n);
        anchor = -1;
      } else if (/^[|>]/.test(s)) {
        owner(n).type ||= "text";
      }
    }
  });
  for (const e of entries) e.value = unquote(e.value);
  return entries;
}

// "replicas:2" is a text. Without the space after the colon it is no key.
// Addresses and paths, such as http://… and C:\…, are not meant.
const GLUED = /^[A-Za-z][\w.-]*:[^\s:/\\]/;

/**
 * check(text) → { line, problem: "tab" | "indent" } for the first line whose
 * indentation is certainly wrong, or null. It only speaks up when the server
 * would refuse the text as well: a half-typed key or anything unusual makes it
 * stay silent for the rest of the document instead of guessing.
 */
export function check(text) {
  let state = START;
  let begin = null; // the last line that does not start with a key, without its dashes: { line, s }
  let blocks; // open lists and maps; full: their last key or item has its value
  let sure;
  const startDocument = () => {
    blocks = [{ column: -1, list: false, full: false }]; // the document itself
    sure = true;
  };
  const enter = (column, list) => {
    const block = last(blocks);
    block.full = block.column !== column || block.list !== list;
    if (block.full) blocks.push({ column, list, full: false });
  };

  startDocument();
  const lines = text.split("\n");
  for (let n = 0; n < lines.length; n++) {
    const line = lines[n], before = state;
    const { tokens, state: after } = tokenizeLine(line, before);
    state = after;
    if (SEPARATOR.test(line)) startDocument();
    // Columns mean nothing inside brackets, quotes and block texts.
    if (SEPARATOR.test(line) || !sure || before.flow || before.quote || inBlockText(line, before)) continue;

    const goesOn = (column) => before.open && column > before.node; // more of the unquoted text above
    const start = line.search(/[^ ]/);
    if (line[start] === "\t" && !goesOn(start)) return { line: n, problem: "tab" };
    const words = wordsOf(tokens);
    const [first] = words;
    if (first && goesOn(first.column)) {
      // Only a key cannot be a part of a text: that is a line indented too
      // far, or the text above was meant to be a key as well.
      if (words.some((w) => w.type === "key")) return begin && GLUED.test(begin.s) ? { line: begin.line, problem: "space" } : { line: n, problem: "indent" };
    } else if (first) {
      const dash = first.type === "punct" && first.s === "-";
      const lead = words.find((w) => w.s !== "-");
      begin = lead && lead.type !== "key" ? { line: n, s: line.slice(lead.column) } : null;
      while (last(blocks).column > first.column) blocks.pop();
      if (last(blocks).list && !dash && blocks[blocks.length - 2].column === first.column) blocks.pop();
      const next = last(blocks).column === first.column && last(blocks).list === dash;
      if (first.type !== "key" && !dash) {
        if (next && GLUED.test(line.slice(first.column))) return { line: n, problem: "space" };
        sure = !next && !last(blocks).full;
      }
      else if (!next && last(blocks).full) return { line: n, problem: "indent" };

      let depth = 0;   // of brackets
      let anchor = -1; // "&x key: value": the key counts as starting at the anchor
      words.forEach(({ type, s, column }, i) => {
        if (type === "punct" && "[{".includes(s)) {
          depth++;
          last(blocks).full = true;
        } else if (type === "punct" && "]}".includes(s)) {
          depth--;
        } else if (depth > 0 || (s === ":" && words[i - 1]?.type === "key")) {
          // nothing that could open or fill a block
        } else if (type === "key") {
          enter(anchor < 0 ? column : anchor, false);
          anchor = -1;
        } else if (type === "punct" && s === "-") {
          enter(column, true);
        } else if (type === "anchor" && s[0] !== "*") {
          if (anchor < 0) anchor = column;
        } else if (type === "marker" || (type === "punct" && !/^[|>]/.test(s))) {
          sure = false; // "--- text", "? key", ": value": valid or not, not judged here
        } else {
          last(blocks).full = true;
        }
      });
    }
  }
  return null;
}

// ------------------------------------------------------------ writing

/**
 * toYAML(value) writes plain data the way the server writes manifests: sorted
 * keys, lists in the column of their key, quotes only where they are needed.
 */
export function toYAML(value, indent = "") {
  const inner = indent + "  ";
  const nested = (v) => typeof v === "object" && v !== null && Object.keys(v).length > 0;
  if (!nested(value)) return `${indent}${scalar(value, inner)}\n`;
  if (Array.isArray(value)) {
    return value.map((v) => `${indent}- ${nested(v) ? toYAML(v, inner).slice(inner.length) : scalar(v, inner) + "\n"}`).join("");
  }
  return Object.keys(value).sort().filter((k) => value[k] !== undefined).map((k) => {
    const v = value[k];
    const text = nested(v) ? "\n" + toYAML(v, Array.isArray(v) ? indent : inner) : ` ${scalar(v, inner)}\n`;
    return `${indent}${scalar(k)}:${text}`;
  }).join("");
}

const UNPRINTABLE = /[\0-\x08\x0b-\x1f\x7f-\x9f\u2028\u2029\ufeff]/;

// indent: where the lines of a longer text go; without it they stay on one line.
function scalar(v, indent) {
  if (Array.isArray(v)) return "[]";
  if (typeof v !== "string") return typeof v === "object" && v !== null ? "{}" : String(v);
  if (indent && /^\S.*\n/.test(v) && !UNPRINTABLE.test(v)) {
    const end = v.endsWith("\n\n") ? "+" : v.endsWith("\n") ? "" : "-";
    return `|${end}\n${v.replace(/\n$/, "").split("\n").map((line) => line && indent + line).join("\n")}`;
  }
  if (v.includes("\n") || UNPRINTABLE.test(v)) {
    return JSON.stringify(v).replace(new RegExp(UNPRINTABLE, "g"), (c) => "\\u" + c.charCodeAt(0).toString(16).padStart(4, "0"));
  }
  if (!v || v === "<<" || plainType(v) !== "text") return `"${v}"`; // "24" and "yes" are texts here
  // No quotes when the text would be read as the same text again.
  const plain = /^[^@`]/.test(v) && tokenizeLine(v).tokens.every(([type]) => type === "plain" || type === "var");
  return plain ? v : `'${v.replaceAll("'", "''")}'`;
}
