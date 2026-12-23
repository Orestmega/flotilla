// Every text the dashboard asks for has to exist, and one that nobody asks for
// any more has to go. A missing text is easy to overlook: t() then shows its
// key, but only on the one page that needs it.
import { test } from "node:test";
import assert from "node:assert/strict";
import { readdirSync, readFileSync } from "node:fs";
import { i18n } from "./i18n-setup.mjs";

const root = new URL("../static/js/", import.meta.url);
const known = Object.keys(i18n.dict.en);
const files = readdirSync(root, { recursive: true }).map(String).filter((f) => f.endsWith(".js"));
const source = new Map(files.map((f) => [f, readFileSync(new URL(f.replaceAll("\\", "/"), root), "utf8")]));

test("every text that is asked for exists", () => {
  const missing = [];
  for (const [file, code] of source) {
    for (const [, key, next] of code.matchAll(/\bt\(\s*"([^"]+)"\s*([+,)])/g)) {
      const exists = next === "+" ? known.some((k) => k.startsWith(key)) : known.includes(key);
      if (!exists) missing.push(`${file}: ${key}`);
    }
  }
  assert.deepEqual(missing, []);
});

test("every text is used somewhere", () => {
  const used = new Set(), beginnings = new Set(); // t("pods.status"), t("status.pod." + s) and t(`audit.action.${a}`)
  for (const [file, code] of source) {
    const code_ = file.startsWith("i18n") ? code.replace(/^ *"[\w.*-]+": .*$/gm, "") : code; // without the dictionaries themselves
    for (const [, key] of code_.matchAll(/["'`]([a-zA-Z]\w*(?:\.[\w-]+)+)["'`]/g)) used.add(key);
    for (const [, start] of code_.matchAll(/["'`]([a-zA-Z]\w*\.(?:[\w-]+\.)*[\w-]*)(?:["']\s*\+|\$\{)/g)) beginnings.add(start);
  }
  const unused = known.filter((key) => !used.has(key) && ![...beginnings].some((start) => key.startsWith(start)));
  assert.deepEqual(unused, []);
});
