// Tests for the YAML editor. Run with: node --test "pkg/ui/jstest/*.test.mjs"
import test from "node:test";
import assert from "node:assert/strict";
import { tokenize, tokenizeLine, outline, documents, check, plainType, toYAML, START } from "../static/js/yaml.js";
import { indent, outdent, backspace, toggleComment, newline, replacement } from "../static/js/textedit.js";
import { explain } from "../static/js/yamlerrors.js";
import { codeText } from "../static/js/i18n-code.js";

const lines = (...l) => l.join("\n");

const MANIFEST = lines(
  "# a comment",
  "kind: Deployment",
  "metadata:",
  "  name: web",
  "spec:",
  "  replicas: 2",
  "  template:",
  "    spec:",
  '      command: ["node", "server.js", "$(PORT)"]',
  "      env:",
  "        - name: MODE",
  '          value: "on"   # quoted, or it would be a boolean',
  "        - name: SCRIPT",
  "          value: |",
  "            echo: no key # no comment",
  "",
  "            done",
  "      ports:",
  "      - name: http",
  "      readinessProbe:",
  "        tcpSocket: {port: http}",
  "---",
  "",
  "kind: Service",
  "metadata: {name: web}",
  "spec:",
  "  ports:",
  "    - port: 8080",
  "",
);

// ------------------------------------------------------------ tokens

// The tokens of a text without the blanks between them, as "type:text".
const words = (text) => tokenize(text).map((line) => line.filter(([type]) => type).map((t) => t.join(":")));

test("the tokens of a line are the line, whatever is in it", () => {
  const odd = ["a: b: c", "- - 'x", "\t\tkey:\tvalue\t", "}{][", "x: |2-  # y", "'", '"\\', ": :", "?", "%YAML 1.1", "--- # a", "...", "&a *b !c", "ключ: значення 🙂"];
  for (const text of [MANIFEST, ...odd, odd.join("\n")]) {
    assert.equal(tokenize(text).map((line) => line.map(([, s]) => s).join("")).join("\n"), text);
  }
});

test("keys, texts, numbers and constants", () => {
  assert.deepEqual(tokenizeLine("  replicas: 2").tokens, [["", "  "], ["key", "replicas"], ["punct", ":"], ["", " "], ["number", "2"]]);
  assert.deepEqual(words("a: text of words"), [["key:a", "punct::", "plain:text of words"]]);
  assert.deepEqual(words("- true"), [["punct:-", "const:true"]]);
  assert.deepEqual(words('"a b": null'), [['key:"a b"', "punct::", "const:null"]]);
});

test("values get the type the server gives them", () => {
  const types = {
    number: ["0", "-12", "+1", "8080", "1.5", ".5", "1e3", "0x1F", "0o17", "0755", "1_000", ".inf", "-.inf", ".nan"],
    bool: ["true", "False", "yes", "on", "OFF", "y", "N"],
    null: ["~", "null", "NULL"],
    text: ["1.4.0", "512Mi", "250m", "12:30", "tRue", "none", "-", "1.5.", "0xZ", "2026-01-31", "--port"],
  };
  for (const [type, values] of Object.entries(types)) {
    for (const v of values) assert.equal(plainType(v), type, v);
  }
});

test("a colon only ends a key when a blank follows", () => {
  assert.deepEqual(words("url: http://localhost:8080/a"), [["key:url", "punct::", "plain:http://localhost:8080/a"]]);
  assert.deepEqual(words("key:value"), [["plain:key:value"]]);
  assert.deepEqual(words("- C:\\apps\\web"), [["punct:-", "plain:C:\\apps\\web"]]);
});

test("comments need a blank before them", () => {
  assert.deepEqual(words("a: b#c # d"), [["key:a", "punct::", "plain:b#c", "comment:# d"]]);
  assert.deepEqual(words("a: 'b # c' # d"), [["key:a", "punct::", "string:'b # c'", "comment:# d"]]);
  assert.deepEqual(words("   # d: e"), [["comment:# d: e"]]);
});

test("quotes: escapes, and texts over several lines", () => {
  assert.deepEqual(words("a: 'it''s'"), [["key:a", "punct::", "string:'it''s'"]]);
  assert.deepEqual(words('a: "say \\"hi\\"" # b'), [["key:a", "punct::", 'string:"say \\"hi\\""', "comment:# b"]]);
  assert.deepEqual(words('a: "one\n  b: # two"\nc: 1'), [["key:a", "punct::", 'string:"one'], ['string:  b: # two"'], ["key:c", "punct::", "number:1"]]);
});

test("block texts end where the indentation does", () => {
  const text = lines("a: |", "  b: # no comment", "", "    deeper", "c: >-", "  text", "- d: |", "    text", "  e: 1");
  assert.deepEqual(words(text), [
    ["key:a", "punct::", "punct:|"], ["string:b: # no comment"], [], ["string:deeper"],
    ["key:c", "punct::", "punct:>-"], ["string:text"],
    ["punct:-", "key:d", "punct::", "punct:|"], ["string:text"], ["key:e", "punct::", "number:1"],
  ]);
});

test("a block text may start with blanks when its indentation is given", () => {
  assert.deepEqual(words("a: |2\n    x\n  y\nb: 1").slice(1, 3), [["string:x"], ["string:y"]]);
});

test("an unquoted text goes on in deeper lines, whatever they start with", () => {
  // The server folds long commands like this.
  const text = lines("- setTimeout(() =>", "  { log('done", "", "  - not a list'), \"[", "  # a comment", "- b: 1", "  c:", "    several", "    'words", "  d: 2");
  assert.deepEqual(words(text), [
    ["punct:-", "plain:setTimeout(() =>"], ["plain:{ log('done"], [], ["plain:- not a list'), \"["], ["comment:# a comment"],
    ["punct:-", "key:b", "punct::", "number:1"], ["key:c", "punct::"], ["plain:several"], ["plain:'words"], ["key:d", "punct::", "number:2"],
  ]);
});

test("brackets, also over several lines", () => {
  assert.deepEqual(words('a: [b, {c: 1}, "d"]')[0], ["key:a", "punct::", "punct:[", "plain:b", "punct:,", "punct:{", "key:c", "punct::", "number:1", "punct:}", "punct:,", 'string:"d"', "punct:]"]);
  assert.deepEqual(words("a: [b,\n c]\nd: |\n  e"), [["key:a", "punct::", "punct:[", "plain:b", "punct:,"], ["plain:c", "punct:]"], ["key:d", "punct::", "punct:|"], ["string:e"]]);
});

test("references to variables have their own colour", () => {
  assert.deepEqual(words('a: "--port=$(PORT)"')[0].slice(2), ['string:"--port=', "var:$(PORT)", 'string:"']);
  assert.deepEqual(words("a: $(HOST):$(PORT)")[0].slice(2), ["var:$(HOST)", "plain::", "var:$(PORT)"]);
  assert.deepEqual(words("a: $$(PORT) $(date +%s)")[0].slice(2), ["plain:$$(PORT) $(date +%s)"]);
});

test("anchors and tags", () => {
  assert.deepEqual(words("a: &x !!str b\nc: *x"), [["key:a", "punct::", "anchor:&x", "anchor:!!str", "plain:b"], ["key:c", "punct::", "anchor:*x"]]);
});

test("--- starts afresh, even after a quote that was never closed", () => {
  const { state } = tokenizeLine('a: "b');
  assert.equal(state.quote, '"');
  assert.deepEqual(tokenizeLine("---  ", state), { tokens: [["marker", "---"], ["", "  "]], state: START });
});

// ------------------------------------------------------------ structure

test("outline knows the line of every key and item", () => {
  const at = Object.fromEntries(outline(MANIFEST).map((e) => [`${e.doc} ${e.path.join(".")}`, e]));
  const line = (key) => at[key]?.line;
  assert.equal(line("1 kind"), 1);
  assert.equal(line("1 spec.template.spec.command.2"), 8);
  assert.equal(line("1 spec.template.spec.env.0.value"), 11);
  assert.equal(line("1 spec.template.spec.env.1.name"), 12);
  assert.equal(line("1 spec.template.spec.ports.0.name"), 18, "a list in the column of its key");
  assert.equal(line("1 spec.template.spec.readinessProbe.tcpSocket.port"), 20);
  assert.equal(line("2 metadata.name"), 24);
  assert.equal(line("2 spec.ports.0.port"), 27);
  assert.equal(Object.keys(at).some((k) => k.includes("echo")), false, "a block text has no keys");
});

test("outline knows types and values", () => {
  const entries = outline('a: "8080"\nb: 8080\nc: yes\nd: ~\ne:\nf: [1]\ng: {}\nh: |\n  x\ni: *a\nj: "$(A):$(B)"');
  assert.deepEqual(entries.filter((e) => e.path.length === 1).map((e) => [e.path[0], e.type, e.value]), [
    ["a", "text", "8080"], ["b", "number", "8080"], ["c", "bool", "yes"], ["d", "null", "~"], ["e", "", ""],
    ["f", "list", ""], ["g", "map", ""], ["h", "text", ""], ["i", "alias", "*a"], ["j", "text", "$(A):$(B)"],
  ]);
});

test("outline goes on after a mistake", () => {
  const paths = outline("a:\n  b: 1\n c: 2\n]\nd: 'x\ny'\ne: 1").map((e) => e.path.join("."));
  assert.deepEqual(paths, ["a", "a.b", "a.c", "d", "e"]);
});

test("documents are counted like the server counts them", () => {
  assert.deepEqual(documents(MANIFEST), [{ start: 0, first: 1, end: 21 }, { start: 22, first: 23, end: 29 }]);
  assert.deepEqual(documents("---\n# nothing\n--- \na: 1\n--- # the next\nb: 1\n--- text\nc: 1"), [
    { start: 0, first: -1, end: 0 }, { start: 0, first: -1, end: 2 }, { start: 2, first: 3, end: 4 }, { start: 4, first: 5, end: 8 },
  ]);
  assert.deepEqual(outline("a: 1\n--- text\nb: 1\n--- # the next\nc: 1").map((e) => e.doc), [1, -1, 2], "the server never reads b");
  assert.deepEqual(tokenize("--- # the next")[0], [["marker", "---"], ["", " "], ["comment", "# the next"]]);
});

test("toYAML writes what the server would write", () => {
  assert.equal(toYAML({ spec: { ports: [{ port: 80, name: "http" }], env: [], tags: ["a", ["b", "c"]], on: true, none: null }, kind: "X", skip: undefined }), lines(
    "kind: X", "spec:", "  env: []", "  none: null", '  "on": true', "  ports:", "  - name: http", "    port: 80", "  tags:", "  - a", "  - - b", "    - c", ""));
  const written = { web: "web", 24: '"24"', "": '""', yes: '"yes"', "1.4.0": "1.4.0", "a: b": "'a: b'", "it's: x": "'it''s: x'", "- a": "'- a'", "--port": "--port", "$(PORT)": "$(PORT)", "a #b": "'a #b'", "@x": "'@x'", " a": "' a'", "a\r\n": '"a\\r\\n"' };
  for (const [text, yaml] of Object.entries(written)) assert.equal(toYAML([text]), `- ${yaml}\n`, text);
  assert.equal(toYAML({ sh: "if x; then\n  y\nfi\n", list: ["a\nb"] }), lines("list:", "- |-", "  a", "  b", "sh: |", "  if x; then", "    y", "  fi", ""));
});

test("outline reads what toYAML has written", () => {
  const e = outline(toYAML({ a: [{ b: "x: 'y'" }, { b: "24" }] })).filter((x) => x.path[2] === "b");
  assert.deepEqual(e.map((x) => [x.line, x.type, x.value]), [[1, "text", "x: 'y'"], [2, "text", "24"]]);
});

// ------------------------------------------------------------ local check

test("broken indentation is found at its line", () => {
  const broken = [
    ["tab", 1, "a:\n\tb: 1"],
    ["tab", 1, "a:\n  \tb: 1"],
    ["tab", 2, "a:\n  b: 1\n\t\nc: 1"],
    ["tab", 2, "a: |\n  text\n\t# comment"],
    ["indent", 1, "name: web\n  replicas: 2"],
    ["indent", 1, 'name: "web"\n  replicas: 2'],
    ["indent", 2, "a:\n    b: 1\n  c: 1"],
    ["indent", 2, "a:\n    - b\n  - c"],
    ["indent", 2, "a:\n  - b\n  c: 1"],
    ["indent", 1, "a: [1]\n  b: 1"],
    ["indent", 1, "a: 1\n- b"],
    ["indent", 1, "  a: 1\nb: 1"],
    ["indent", 4, "a: 1\n---\nb:\n    c: 1\n  d: 1"],
    ["indent", 3, "a: |\n    text\n\n  b: 1"],
  ];
  for (const [problem, line, text] of broken) assert.deepEqual(check(text), { line, problem }, text);
});

test("a missing space after a colon is found at its own line", () => {
  const glued = [
    [1, "spec:\n  replicas:2\n  limit: 10"], // read as the text "replicas:2", so the line below looks wrong
    [2, "spec:\n  limit: 10\n  replicas:2\n  x: 1"],
    [0, "kind:Deployment\nmetadata:\n  name: a"],
    [1, "env:\n- name:MODE\n  value: a"],
    [2, "a: 1\nargs:\n  first:$(PORT)\n  second: 2"],
  ];
  for (const [line, text] of glued) assert.deepEqual(check(text), { line, problem: "space" }, text);
  const fine = ["command:\n- node\n- a:b", "image: node:18\nurl: http://x", "dir:\n  C:\\apps\nb: 1", "note:\n  see chapter:two\nb: 1"];
  for (const text of fine) assert.equal(check(text), null, text);
  assert.deepEqual(check("image: node:18\n  tag: x"), { line: 1, problem: "indent" });
});

test("no false alarms", () => {
  const fine = [
    MANIFEST,
    "a:\n- b\n- c: 1\n  d: 1\ne: 1",
    "- a\n- - b\n  - c\n-\n  d: 1\n-   e: 1\n    f: 1",
    "a: some words\n  that go on - and on\n\n  - and on\n  \tand on\nb: 1",
    "a: [1,\n2,\n\t3]\nb: {c: 1,\n d: 1}",
    'a: "one\n\ttwo\nthree"\nb: 1',
    "a: |\n  one\n  \ttwo\n    three: four\nb: 1",
    "a: &x\n  b: 1\nc: *x\n&y d: 1\ne: !!str\n  f",
    "- &x a: 1\n  b: 1",
    "? a\n: b\nc: 1",
    "a:\n  # comment\n      # comment\n  b: 1\n# comment\nc: 1",
    '{"a": 1,\n "b": [\n1]}',
    "%YAML 1.1",
    "",
  ];
  for (const text of fine) assert.equal(check(text), null, text);
});

test("a line that is still being typed is not a mistake", () => {
  for (const line of ["  re", "  replicas", '  "a', "  [", "re"]) {
    assert.equal(check(`spec:\n  kind: x\n${line}`), null, line);
  }
});

// ------------------------------------------------------------ keys

// press(newline, "a:¦") → "a:\n  ¦". The caret is ¦, a selection is «…».
function press(key, marked) {
  const start = marked.search(/[¦«]/);
  const end = marked.includes("»") ? marked.indexOf("»") - 1 : start;
  const r = key({ text: marked.replace(/[¦«»]/g, ""), start, end });
  if (!r) return null;
  return r.text.slice(0, r.start) + (r.start === r.end ? "¦" : `«${r.text.slice(r.start, r.end)}»`) + r.text.slice(r.end);
}

test("Tab goes to the next even column, or moves the selected lines", () => {
  assert.equal(press(indent, "¦a: 1"), "  ¦a: 1");
  assert.equal(press(indent, "a: b¦c"), "a: b  ¦c");
  assert.equal(press(indent, "a: ¦"), "a:  ¦");
  assert.equal(press(indent, "a:\n«b: 1\n\nc: 2\n»d: 3"), "a:\n«  b: 1\n\n  c: 2\n»d: 3", "not the empty line, and not the one after the selection");
  assert.equal(press(indent, "a«b»c"), "  a«b»c");
  assert.equal(press(indent, "a\n«\n»b"), null);
});

test("Shift+Tab moves lines back, as far as they go", () => {
  assert.equal(press(outdent, "    a: ¦1"), "  a: ¦1");
  assert.equal(press(outdent, " ¦   a"), "¦  a");
  assert.equal(press(outdent, "«    a\n   b\n c\nd\n\te»"), "«  a\n b\nc\nd\ne»");
  assert.equal(press(outdent, "a¦"), null);
});

test("Backspace in the indentation goes one level back", () => {
  assert.equal(press(backspace, "      ¦a"), "    ¦a");
  assert.equal(press(backspace, "a:\n     ¦"), "a:\n    ¦");
  for (const text of ["  a¦", "¦  a", " ¦a", "«  »a", "a:\n¦b", "\t\t¦a"]) assert.equal(press(backspace, text), null, "left to the browser: " + text);
});

test("Ctrl+/ comments lines out and in", () => {
  assert.equal(press(toggleComment, "  a: 1¦"), "  # a: 1¦");
  assert.equal(press(toggleComment, "  # a: ¦1"), "  a: ¦1");
  assert.equal(press(toggleComment, "  #a: 1¦"), "  a: 1¦");
  assert.equal(press(toggleComment, "«  a:\n    b: 1\n\n  # c\n»d"), "«  # a:\n  #   b: 1\n\n  # # c\n»d", "in one column, comments too");
  assert.equal(press(toggleComment, "«  # a:\n  #   b: 1\n\n  # # c\n»d"), "«  a:\n    b: 1\n\n  # c\n»d", "and exactly back");
  assert.equal(press(toggleComment, "a\n  ¦"), "a\n  # ¦");
});

test("Enter starts the new line where the next key goes", () => {
  const cases = [
    ["a: 1¦", "a: 1\n¦"],
    ["  a: 1¦\nb: 2", "  a: 1\n  ¦\nb: 2"],
    ["  a:¦", "  a:\n    ¦"],
    ["  a:   # note¦", "  a:   # note\n    ¦"],
    ["a: &x¦", "a: &x\n  ¦"],
    ["a: |¦", "a: |\n  ¦"],
    ["- name: http¦", "- name: http\n  ¦"],
    ["  - a:¦", "  - a:\n      ¦"],
    ["  - text¦", "  - text\n  ¦"],
    ["- - a¦", "- - a\n  ¦"],
    ["a: [¦", "a: [\n  ¦"],
    ["a: [\n  1,¦", "a: [\n  1,\n  ¦"],
    ["    deep: 1\n  # comment¦", "    deep: 1\n  # comment\n  ¦"],
    ["a: 1¦  # note", "a: 1\n¦# note"],
    ["a: x¦ y", "a: x\n¦y"],
    ["a: «x»y", "a: \n  ¦y"],
  ];
  for (const [before, after] of cases) assert.equal(press(newline, before), after);
});

test("Enter in front of a line moves it down, without leaving blanks behind", () => {
  assert.equal(press(newline, "a:\n  ¦b: 1"), "a:\n\n  ¦b: 1");
  assert.equal(press(newline, "a:\n    ¦"), "a:\n\n    ¦");
  assert.equal(press(newline, "¦a"), "\n¦a");
});

test("Enter keeps block texts and quotes as they are", () => {
  assert.equal(press(newline, "a: |\n  if x:¦"), "a: |\n  if x:\n  ¦");
  assert.equal(press(newline, "a: |\n  one¦  two"), "a: |\n  one\n  ¦  two");
  assert.equal(press(newline, 'a: "x\n   y:¦"'), 'a: "x\n   y:\n   ¦"');
});

test("only what changed is replaced, so that undo works in small steps", () => {
  assert.deepEqual(replacement("a: 1\nb: 2", "a: 1\n  b: 2"), { from: 5, to: 5, insert: "  " });
  assert.deepEqual(replacement("aaa", "aa"), { from: 2, to: 3, insert: "" });
  assert.deepEqual(replacement("same", "same"), { from: 4, to: 4, insert: "" });
});

// ------------------------------------------------------------ answers of the server

const APP = lines(
  "apiVersion: flotilla/v1", "kind: Deployment", "metadata:", "  name: web", "spec:", "  replicas: 0", "  template:", "    spec:",
  '      command: ["node", "-v"]', "      env:", "        - name: A", '          value: "1"', "        - name: B", '          value: "2"',
  "      ports:", "        - name: http", "      readinessProbe:", "        tcpSocket: {port: http}", "");
const SERVICE = lines("---", "", "kind: Service", "metadata:", "  name: web", "spec:", "  ports:", "    - port: 99999", "");

const worded = (hint) => assert.ok(!hint || codeText.en["code.hint." + hint], "no wording for " + hint);

// The messages below are real answers, with the line (from 1) a person would point at.
test("YAML mistakes are found where they were made", () => {
  const cases = [
    [6, "tab", "  replicas", "\treplicas", "line 6: found character that cannot start any token"],
    [7, "indent", "  template:", "    template:", "line 7: mapping values are not allowed in this context"],
    [7, "indent", "  template:", " template:", "line 6: did not find expected key"],
    [13, "indent", "        - name: B", "       - name: B", "line 12: did not find expected key"],
    [6, "colon", "replicas: 0", "replicas 0", "line 7: mapping values are not allowed in this context"],
    [3, "colon", "metadata:", "metadata", "line 4: could not find expected ':'"],
    [6, "space", "replicas: 0", "replicas:0", "line 7: mapping values are not allowed in this context"],
    [19, "dash", "http}\n", "http}\n-x\n", "line 20: could not find expected ':'"],
    [9, "bracket", '"-v"]', '"-v"', "line 9: did not find expected ',' or ']'"],
    [10, "comma", '["node", "-v"]', '["node"\n  "-v"]', "line 9: did not find expected ',' or ']'"],
    [9, "structure", '"-v"]', '"-v"]]', "line 8: did not find expected key"],
    [12, "quote", '"1"', '"1', "line 13: did not find expected key"],
    [12, "colonInText", '"1"', "a: b", "line 12: mapping values are not allowed in this context"],
    [12, "start", '"1"', "@a", "line 12: found character that cannot start any token"],
    [12, "start", '"1"', "*abc", "unknown anchor 'abc' referenced"],
    [12, "escape", '"1"', '"C:\\web"', "line 12: found unknown escape character"],
  ];
  for (const [line, hint, a, b, message] of cases) {
    const [p, ...more] = explain(APP.replace(a, () => b), { message: `document 1: yaml: ${message}` });
    assert.deepEqual([p.line + 1, p.hint, more.length], [line, hint, 0], message);
    worded(hint);
    assert.equal(p.message, message.replace(/^line \d+: /, ""), "without the server's line number, which may be another one");
  }
});

test("fields are found by their name or path", () => {
  const type = (got, field, want) => `json: cannot unmarshal ${got} into Go struct field Deployment.${field} of type ${want}`;
  const cases = [
    [6, "unknownField", "replicas", "replica", 'json: unknown field "replica"'],
    [14, "text", '"2"', "2", type("number", "spec.template.spec.env.1.value", "string")],
    [14, "text", '"2"', "yes", type("bool", "spec.template.spec.env.value", "string")],
    [6, "number", "replicas: 0", "replicas: two", type("string", "spec.replicas", "int")],
    [9, "list", '["node", "-v"]', "node -v", type("string", "spec.template.spec.command", "[]string")],
    [18, "map", "{port: http}", "[http]", type("array", "spec.template.spec.readinessProbe.tcpSocket", "api.TCPSocketAction")],
    [4, "single", "name: web", "name: {a: b}", type("object", "metadata.name", "string")],
    [19, "memory", "http}\n", "http}\n      resources: {limits: {memory: 512Mb}}\n", 'invalid memory quantity "512Mb"'],
  ];
  for (const [line, hint, a, b, message] of cases) {
    const [p] = explain(APP.replace(a, () => b), { message: `document 1 (Deployment): ${message}` });
    assert.deepEqual([p.line + 1, p.hint], [line, hint], message);
    worded(hint);
  }
  assert.deepEqual(explain(APP.replace('"2"', "2"), { message: `document 1 (Deployment): ${cases[1][4]}` })[0].vars, { name: "value", value: "2" });
  assert.deepEqual(explain(APP, { message: 'document 1: unknown kind "Deployment"' }).map((p) => [p.line, p.hint]), [[1, "unknownKind"]]);
  assert.deepEqual(explain("# x\n\na: 1", { message: "document 1: missing kind" }).map((p) => [p.line, p.hint]), [[2, "missingKind"]]);
});

test("lines of later documents are counted from the top", () => {
  const text = APP + SERVICE;
  assert.deepEqual(explain(text.replace("spec:\n  ports:", "spec:\n  ports"), { message: "document 2: yaml: line 7: mapping values are not allowed in this context" }).map((p) => [p.line + 1, p.hint]), [[25, "colon"]]);
  assert.equal(explain(text, { message: 'document 2 (Service): json: unknown field "port"' })[0].line + 1, 26);
});

test("each object has its own result", () => {
  const results = [
    { kind: "Deployment", name: "web", action: "failed", error: 'invalid object: spec.replicas: must not be negative; spec.template.spec.readinessProbe: port "http" is not declared in spec.ports; spec.template.spec.workingDir: required' },
    { kind: "Service", name: "web", action: "failed", error: "invalid object: spec.ports[0].port: must be between 1 and 65535" },
    { kind: "Role", name: "x", action: "created" },
  ];
  const problems = explain(`# only a comment\n---\n${APP}${SERVICE}---\nkind: Role`, { body: { results } });
  assert.deepEqual(problems.map((p) => [p.line + 1, p.hint, p.object, p.action]), [
    [8, "negative", "Deployment web", undefined],
    [20, "noPort", "Deployment web", undefined], // the line with the port, not the one with "readinessProbe:"
    [10, "required", "Deployment web", undefined], // missing: the line of what it belongs to
    [28, "between", "Service web", undefined],
    [0, undefined, "Role x", "created"],
  ]);
  assert.equal(problems[2].vars.name, "workingDir");
  const [denied] = explain(APP, { body: { results: [{ kind: "Deployment", name: "web", action: "failed", error: "forbidden: you may not update deployments in the cluster" }] } });
  assert.deepEqual([denied.line + 1, denied.hint], [4, "forbidden"]);
});

test("the usual messages of the validation have a hint", () => {
  const cases = [
    ["spec.schedule: required", "required", { name: "schedule" }],
    ["spec.ports: at least one port is required", "required", { name: "ports" }],
    ["metadata.name: \"Web\" must consist of lower case alphanumerics, '-' or '.', and start and end with an alphanumeric", "name", { value: "Web" }],
    ['spec.template.spec.env[0].name: invalid environment variable name "1A"', "envName", { value: "1A" }],
    ['metadata.labels: invalid value "a b" for key "team"', "label", { value: "a b" }],
    ['spec.template.spec.ports[1].name: duplicate port name "http"', "duplicate", { value: "http" }],
    ["spec.minReplicas: must be at least 1", "atLeast", { name: "minReplicas", n: "1" }],
    ["spec.ports[0].port: must be between 1 and 65535", "between", { name: "port", from: "1", to: "65535" }],
    ["spec.template.spec.restartPolicy: must be Always, OnFailure or Never", "oneOf", { name: "restartPolicy", values: "Always, OnFailure, Never" }],
    ["spec.strategy.type: must be RollingUpdate or Recreate", "oneOf", { values: "RollingUpdate, Recreate" }],
    ['spec.selector: app=a does not match template labels app=b', "selector", {}],
    ["spec.template.spec.resources: memory request must not exceed the limit", "limit", {}],
    ["spec.template.spec.source.git.subdir: must stay inside the repository", "", {}],
  ];
  for (const [error, hint, vars] of cases) {
    const [p] = explain(APP, { body: { results: [{ kind: "Deployment", name: "web", action: "failed", error: "invalid object: " + error }] } });
    assert.equal(p.hint, hint, error);
    worded(hint);
    for (const [k, v] of Object.entries(vars)) assert.equal(p.vars[k], v, error);
  }
});

test("both languages have the same wordings, with the same values in them", () => {
  const { en, uk } = codeText;
  const values = (s) => (s.match(/\{\w+\}/g) || []).sort();
  assert.deepEqual(Object.keys(en), Object.keys(uk));
  for (const key of Object.keys(en)) assert.deepEqual(values(en[key]), values(uk[key]), key);
});

test("other errors have no line", () => {
  assert.deepEqual(explain(APP, { message: "Cannot reach flotilla" }), [{ line: -1, message: "Cannot reach flotilla", hint: "" }]);
  assert.equal(explain("# x", { message: "the manifest is empty" })[0].hint, "empty");
});
