// Tests for the YAML editor. Run with: node --test "pkg/ui/jstest/*.test.mjs"
import test from "node:test";
import assert from "node:assert/strict";
import { tokenize, tokenizeLine, outline, documents, check, plainType, toYAML, START } from "../static/js/yaml.js";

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
  assert.deepEqual(documents(MANIFEST), [{ start: 0, first: 1 }, { start: 22, first: 23 }]);
  assert.deepEqual(documents("---\n# nothing\n--- \na: 1\n--- # no separator\nb: 1"), [{ start: 0, first: -1 }, { start: 0, first: -1 }, { start: 2, first: 3 }]);
  assert.deepEqual(outline("a: 1\n--- # no separator\nb: 1\n---\nc: 1").map((e) => e.doc), [1, -1, 2], "the server never reads b");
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
