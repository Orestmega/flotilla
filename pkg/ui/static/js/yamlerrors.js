// Finds the lines that an answer of the server is about. When it refuses a
// manifest, POST /api/v1/apply names the line of a YAML mistake, or a document
// and a field (document 1 (Deployment): json: unknown field "replica"), or a
// path such as spec.template.spec.env[1].name, always in English and partly in
// the words of the Go library. The editor needs a line to mark, and people need
// to hear what to do: so each problem also gets a hint, the key of a wording in
// js/i18n-code.js. No DOM in here, tested with plain Node.
import { START, tokenizeLine, documents, outline, check } from "./yaml.js";

/**
 * explain(text, error) → an entry for every problem in the answer that refused
 * the manifest text:
 *   line      where it is, counted from 0; -1 if the answer names no place
 *   message   what the server said, without the position
 *   hint      "" or a key: code.hint.{hint}, with the values in vars
 *   object    "Service web", once the server has looked at the single objects
 *   action    what happened to an object that was fine: "created", "unchanged" …
 */
export function explain(text, error) {
  const docs = documents(text);
  const entries = outline(text);
  if (error.body?.results) {
    // Documents without content have no result; the others are in the same order.
    const filled = docs.map((d, i) => i + 1).filter((n) => docs[n - 1].first >= 0);
    return error.body.results.flatMap((r, i) => {
      const object = `${r.kind} ${r.name}`.trim();
      if (!r.error) return [{ line: -1, object, action: r.action }];
      const own = entries.filter((e) => e.doc === filled[i]);
      return r.error.replace(/^invalid object: /, "").split("; ").map((message) => ({ object, message, ...atPath(own, message) }));
    });
  }
  const said = error.body?.message || error.message; // error.message is translated
  const [, number, , message] = /^document (\d+)( \(\w+\))?: (.*)$/s.exec(said) || [];
  const doc = docs[number - 1];
  if (!doc) return [{ line: -1, message: said, hint: said === "the manifest is empty" ? "empty" : "" }];
  const own = entries.filter((e) => e.doc === Number(number));
  return [message.startsWith("yaml: ") ? inText(text.split("\n"), doc, own, message.slice(6)) : inObject(own, doc, message)];
}

const last = (list) => list[list.length - 1];

// ------------------------------------------------------------ YAML mistakes

// The library counts lines from 0 where its parser complains, and from 1 where
// its scanner does; these are the complaints of the parser.
const PARSER = /^(did not find expected (<|node|'-'|key|',')|found (undefined tag|duplicate %|incompatible))/;

function inText(lines, doc, entries, problem) {
  const [, number, message] = /^(?:line (\d+): )?(.*)$/s.exec(problem);
  const alias = /^unknown anchor '(.*)' referenced/.exec(message);
  if (alias) return { message, hint: "start", line: (entries.find((e) => e.value === "*" + alias[1]) || { line: doc.first }).line };

  const states = []; // what the tokenizer knows before each line
  states[doc.start] = START;
  for (let n = doc.start; n < doc.end; n++) states[n + 1] = tokenizeLine(lines[n], states[n]).state;
  const named = number ? doc.start + Number(number) - (PARSER.test(message) ? 0 : 1) : doc.first;
  const at = Math.min(Math.max(named, doc.first), doc.end);

  // An open quote or bracket is only noticed much later: go back to where it was opened.
  const opened = (what) => {
    let n = at;
    while (n > doc.start && states[n][what]) n--;
    return n;
  };
  if (states[at].quote) return { message, hint: "quote", line: opened("quote") };
  if (states[at].flow && states.slice(at, doc.end + 1).every((s) => s.flow)) return { message, hint: "bracket", line: opened("flow") };

  let line = Math.min(at, doc.end - 1);
  while (line > doc.first && /^ *$/.test(lines[line])) line--;

  const words = (n) => tokenizeLine(lines[n], states[n]).tokens.filter(([type]) => type && type !== "comment");
  const goesOn = (n) => states[n].open && lines[n].search(/\S/) > states[n].node;
  if (/^(mapping values|could not find expected ':')/.test(message)) {
    // A key without its colon is just a text, which might go on in the next
    // line: that is why the server complains about the line after it.
    let above = at - 1;
    while (above > doc.first && (!words(above).length || goesOn(above))) above--;
    if (above >= doc.first && words(above).every(([type]) => ["plain", "number", "const", "var"].includes(type))) {
      const hint = /^\s*-\S/.test(lines[above]) ? "dash" : /^\s*[\w.-]+:\S/.test(lines[above]) ? "space" : "colon";
      return { message, hint, line: above };
    }
    return { message, hint: goesOn(line) ? "indent" : "colonInText", line };
  }

  const local = check(lines.slice(doc.start, doc.end).join("\n"));
  if (local && doc.start + local.line === line) return { message, hint: local.problem, line };
  const hint = /^ *\t/.test(lines[line]) ? "tab"
    : /start any token|alphabetic or numeric|comment or line break/.test(message) ? "start"
    : /escape character|hexdecimal/.test(message) ? "escape"
    : /expected ',' or/.test(message) ? "comma"
    : /expected (key|'-'|node|<)|sequence entries/.test(message) ? "structure" : "";
  return { message, hint, line };
}

// ------------------------------------------------------------ fields

const TYPES = { number: "number", string: "text", bool: "bool", array: "list", object: "map" };

// Mistakes that show up when a document is turned into an object.
function inObject(entries, doc, problem) {
  const message = problem.replace(/^json: /, "");
  const at = (entry, hint, vars = {}) => ({ message, hint, vars, line: entry ? entry.line : doc.first });
  const named = (name) => entries.find((e) => last(e.path) === name);

  let m = /^cannot unmarshal (\w+)(?: \S+)? into Go struct field (.+) of type (\S+)$/.exec(message);
  if (m) {
    const [, got, field, want] = m;
    const path = field.split(".").slice(1).join("."); // without the name of the Go type
    // Go before 1.27 leaves out the numbers of list items.
    const similar = entries.filter((e) => e.path.filter((s) => typeof s !== "number").join(".") === path);
    const entry = entries.find((e) => e.path.join(".") === path) || similar.find((e) => e.type === TYPES[got]) || similar[0];
    const hint = want === "string" ? (got === "array" || got === "object" ? "single" : "text")
      : /^u?int/.test(want) ? "number" : want === "bool" ? "bool" : want.startsWith("[]") ? "list" : "map";
    return at(entry, hint, { name: last(path.split(".")), value: entry?.value || "" });
  }
  if ((m = /^unknown field "(.*)"$/.exec(message))) return at(named(m[1]), "unknownField", { name: m[1] });
  if ((m = /^unknown kind "(.*)"$/.exec(message))) return at(named("kind"), "unknownKind", { name: m[1] });
  if ((m = /^invalid (cpu|memory) quantity "(.*)"$/.exec(message))) {
    return at(entries.find((e) => last(e.path) === m[1] && e.value === m[2]), m[1], { value: m[2] });
  }
  return at(null, message === "missing kind" ? "missingKind" : message.includes("into Go value of type") ? "notObject" : "");
}

// What the validation of the server says most often, and the hints for it.
const RULES = [
  [/^(required|at least one)/, "required"],
  [/lower case alphanumeric/, "name"],
  [/^invalid environment variable name/, "envName"],
  [/^invalid (key|value)/, "label"],
  [/^duplicate/, "duplicate"],
  [/^must not be negative/, "negative"],
  [/^must be at least (?<n>\d+)/, "atLeast"],
  [/^must be between (?<from>\d+) and (?<to>\d+)/, "between"],
  [/^must be (?<values>\w+(, \w+)* or \w+)$/, "oneOf"],
  [/is not declared in spec\.ports/, "noPort"],
  [/does not match template labels/, "selector"],
  [/must not exceed the limit/, "limit"],
];

// Mistakes that the validation of an object finds: "spec.ports[0].port: must be …".
function atPath(entries, message) {
  const [, path, text] = /^((?:metadata|spec|data)[\w.[\]-]*): (.*)$/s.exec(message) || [];
  if (!path) {
    // It is about the object as a whole, e.g. a missing permission: its name will do.
    const entry = entries.find((e) => e.path.join(".") === "metadata.name") || entries[0];
    return { line: entry ? entry.line : -1, hint: message.startsWith("forbidden: ") ? "forbidden" : "" };
  }
  const steps = path.match(/[^.[\]]+/g).map((s) => (/^\d+$/.test(s) ? Number(s) : s));
  const within = (e, n) => steps.slice(0, n).every((s, i) => s === e.path[i]);
  // What is missing has no line, but what it is missing from has one.
  let depth = steps.length;
  while (depth > 0 && !entries.some((e) => e.path.length === depth && within(e, depth))) depth--;
  const inside = entries.filter((e) => within(e, depth));
  // Often the message quotes the value: then its line can be found inside that part.
  const quoted = /"([^"]+)"/.exec(text)?.[1];
  const entry = (quoted && inside.find((e) => e.value === quoted || last(e.path) === quoted)) || inside[0];
  const [rule, hint] = RULES.find(([pattern]) => pattern.test(text)) || [/$/, ""];
  const vars = { name: last(steps), value: quoted, ...rule.exec(text).groups };
  if (vars.values) vars.values = vars.values.replace(" or ", ", "); // "or" is English
  return { line: entry ? entry.line : -1, hint, vars };
}
