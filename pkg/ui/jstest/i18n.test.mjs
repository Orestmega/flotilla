import test from "node:test";
import assert from "node:assert/strict";
import { readdirSync, readFileSync } from "node:fs";
import { i18n, inLang } from "./i18n-setup.mjs";

const { dict, fill, t } = i18n;

// ------------------------------------------------------------ plural forms

test("Ukrainian words agree with their number", () => {
  const text = "{n} {n|екземпляр|екземпляри|екземплярів}";
  const cases = [
    [0, "0 екземплярів"], [1, "1 екземпляр"], [2, "2 екземпляри"], [4, "4 екземпляри"], [5, "5 екземплярів"],
    [11, "11 екземплярів"], [12, "12 екземплярів"], [13, "13 екземплярів"], [14, "14 екземплярів"],
    [21, "21 екземпляр"], [22, "22 екземпляри"], [25, "25 екземплярів"],
    [101, "101 екземпляр"], [111, "111 екземплярів"], [112, "112 екземплярів"], [122, "122 екземпляри"],
  ];
  for (const [n, want] of cases) assert.equal(fill(text, { n }, "uk"), want);
});

test("English words agree with their number", () => {
  const text = "{n} {n|instance|instances}";
  const cases = [[0, "0 instances"], [1, "1 instance"], [2, "2 instances"], [11, "11 instances"], [21, "21 instances"]];
  for (const [n, want] of cases) assert.equal(fill(text, { n }, "en"), want);
});

test("numbers may be strings", () => {
  assert.equal(fill("{n} {n|ядро|ядра|ядер}", { n: "1" }, "uk"), "1 ядро");
  assert.equal(fill("{n} {n|ядро|ядра|ядер}", { n: "3" }, "uk"), "3 ядра");
  assert.equal(fill("{n} {n|ядро|ядра|ядер}", { n: "12" }, "uk"), "12 ядер");
  assert.equal(fill("{n} {n|core|cores}", { n: "1" }, "en"), "1 core");
  assert.equal(fill("{n} {n|core|cores}", { n: "8" }, "en"), "8 cores");
});

test("fractions use the form for 2, or a fourth form when there is one", () => {
  assert.equal(fill("{n} {n|ядро|ядра|ядер}", { n: 1.5 }, "uk"), "1.5 ядра");
  assert.equal(fill("{n} {n|ядро|ядра|ядер}", { n: "0,5" }, "uk"), "0,5 ядра");
  assert.equal(fill("{n} {n|екземпляр|екземпляри|екземплярів|екземпляра}", { n: 2.5 }, "uk"), "2.5 екземпляра");
  assert.equal(fill("{n} {n|core|cores}", { n: 1.5 }, "en"), "1.5 cores");
});

test("a value that is not a number uses the form for many", () => {
  assert.equal(fill("{n} {n|ядро|ядра|ядер}", { n: "?" }, "uk"), "? ядер");
  assert.equal(fill("{n} {n|core|cores}", { n: "?" }, "en"), "? cores");
});

test("forms work for a variable with any name", () => {
  inLang("uk", () => {
    assert.equal(t("totals.apps", { n: 1, pods: 3 }), "1 застосунок, 3 екземпляри");
    assert.equal(t("totals.apps", { n: 5, pods: 21 }), "5 застосунків, 21 екземпляр");
  });
  inLang("en", () => {
    assert.equal(t("totals.apps", { n: 1, pods: 3 }), "1 app, 3 instances");
    assert.equal(t("totals.apps", { n: 5, pods: 1 }), "5 apps, 1 instance");
  });
});

test("whole sentences agree with their number", () => {
  inLang("uk", () => {
    assert.match(t("config.deleteConfirm", { name: "keys", n: 1 }), /Його використовує 1 застосунок: він не запуститься/);
    assert.match(t("config.deleteConfirm", { name: "keys", n: 2 }), /Його використовують 2 застосунки: вони не запустяться/);
    assert.equal(t("cron.everyNMinutes", { n: "5" }), "кожні 5 хвилин");
    assert.equal(t("cron.everyNHours", { n: "2" }), "кожні 2 години");
  });
  inLang("en", () => {
    assert.match(t("config.deleteConfirm", { name: "keys", n: 1 }), /1 app uses it/);
    assert.match(t("config.deleteConfirm", { name: "keys", n: 2 }), /2 apps use it/);
  });
});

// ------------------------------------------------------------ filling in values

test("unknown names stay, and values are never expanded a second time", () => {
  assert.equal(fill("{a} and {b}", { a: 1 }, "en"), "1 and {b}");
  assert.equal(fill("{a} {b}", { a: "{b}", b: 2 }, "en"), "{b} 2");
  assert.equal(fill("{toString}", {}, "en"), "{toString}");
  assert.equal(fill("nothing to fill {n}", null, "en"), "nothing to fill {n}");
});

test("t() falls back to English, then to the given text, then to the key", () => {
  dict.en["test.onlyEnglish"] = "{n} {n|thing|things}";
  try {
    inLang("uk", () => {
      assert.equal(t("test.onlyEnglish", { n: 2 }), "2 things"); // an English text keeps the English rules
      assert.equal(t("role.deployer", {}, "deployer"), "deployer");
      assert.equal(t("role.deployer", {}, ""), "");
      assert.equal(t("no.such.key"), "no.such.key");
    });
  } finally {
    delete dict.en["test.onlyEnglish"];
  }
});

// ------------------------------------------------------------ dictionaries

const placeholders = (text) => [...text.matchAll(/\{(\w+)(?:\|[^{}]*)?\}/g)];
const names = (text) => [...new Set(placeholders(text).map((m) => m[1]))].sort();

test("both languages have the same keys", () => {
  assert.deepEqual(Object.keys(dict.uk).sort(), Object.keys(dict.en).sort());
});

test("every key is defined once", () => {
  // the files are merged, so a second definition would silently replace the first
  const base = new URL("../static/js/", import.meta.url);
  const seen = new Map();
  for (const file of readdirSync(base).filter((f) => /^i18n.*\.js$/.test(f))) {
    const [en, uk = ""] = readFileSync(new URL(file, base), "utf8").split(/\n {2}uk: \{/);
    for (const [code, source] of [["en", en], ["uk", uk]]) {
      for (const [, key] of source.matchAll(/"([\w-]+(?:\.[\w-]+)+)": "/g)) {
        assert.ok(!seen.has(`${code} ${key}`), `${code} ${key} is in ${seen.get(`${code} ${key}`)} and in ${file}`);
        seen.set(`${code} ${key}`, file);
      }
    }
  }
  assert.ok(seen.size > 1000, "the pattern no longer finds the keys");
});

test("Ukrainian texts use one apostrophe, «these quotes» and no letters of another alphabet", () => {
  for (const [key, text] of Object.entries(dict.uk)) {
    assert.doesNotMatch(text.replace('"{value}"', ""), /[’ʼ‘`"]/, key); // in the hint how to quote a value in YAML
    assert.doesNotMatch(text, /[ыэъё]/i, key);
    for (const [word] of text.matchAll(/[\p{L}']+/gu)) {
      assert.ok(!/\p{Script=Cyrillic}/u.test(word) || !/\p{Script=Latin}/u.test(word), `${key}: ${word}`);
    }
  }
});

test("both languages use the same placeholders", () => {
  for (const key of Object.keys(dict.en)) assert.deepEqual(names(dict.uk[key]), names(dict.en[key]), key);
});

test("every plural lists the right number of forms", () => {
  for (const [code, counts] of [["en", [2]], ["uk", [3, 4]]]) {
    for (const [key, text] of Object.entries(dict[code])) {
      for (const [whole] of placeholders(text)) {
        if (whole.includes("|")) assert.ok(counts.includes(whole.split("|").length - 1), `${code} ${key}: ${whole}`);
      }
    }
  }
});

test("a word after a number always has plural forms", () => {
  // units (5 с, 5 хв, 5 год; s, min, h) and some words do not change
  const units = { uk: /^(с|хв|год)$/, en: /^(s|min|h|of|more|not|updating|starting|stopped|paused)$/ };
  for (const code of ["en", "uk"]) {
    for (const [key, text] of Object.entries(dict[code])) {
      for (const [, word] of text.matchAll(/\{n\} (\p{L}+)/gu)) assert.match(word, units[code], `${code} ${key}: "${text}"`);
    }
  }
});
