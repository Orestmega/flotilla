import test from "node:test";
import assert from "node:assert/strict";
import { i18n, inLang } from "./i18n-setup.mjs";
import { age, dateTime, fmtCPU, fmtMem } from "../static/js/dom.js";

const ago = (seconds) => new Date(Date.now() - seconds * 1000 - 200).toISOString();

test("ages are words, not letters", () => {
  const cases = [
    [0, "щойно", "just now"], [5, "5 с тому", "5 s ago"], [60, "1 хв тому", "1 min ago"], [3 * 3600, "3 год тому", "3 h ago"],
    [86400, "1 день тому", "1 day ago"], [2 * 86400, "2 дні тому", "2 days ago"], [11 * 86400, "11 днів тому", "11 days ago"],
  ];
  for (const [seconds, uk, en] of cases) {
    inLang("uk", () => assert.equal(age(ago(seconds)), uk));
    inLang("en", () => assert.equal(age(ago(seconds)), en));
  }
  assert.equal(age(null), "");
  inLang("uk", () => assert.equal(age(new Date(Date.now() + 60000).toISOString()), "щойно")); // a clock that runs ahead
});

test("dates follow the language of the dashboard, not the one of the browser", () => {
  const date = new Date(2026, 11, 4, 15, 4, 5);
  inLang("uk", () => {
    assert.equal(i18n.locale(), "uk-UA");
    assert.equal(dateTime(date.toISOString()), "04.12.2026, 15:04:05");
  });
  inLang("en", () => {
    assert.match(i18n.locale(), /^en/);
    assert.equal(dateTime(date.toISOString()), date.toLocaleString(i18n.locale()));
  });
  assert.equal(dateTime(null), "");
});

test("numbers and units", () => {
  const cases = [
    [fmtCPU, 0, "0", "0"], [fmtCPU, 50, "0,05", "0.05"], [fmtCPU, 1500, "1,5", "1.5"], [fmtCPU, 2000, "2", "2"],
    [fmtMem, 0, "0 Б", "0 B"], [fmtMem, 512 * 1024, "512 КБ", "512 KB"], [fmtMem, 120.5 * 2 ** 20, "120,5 МБ", "120.5 MB"], [fmtMem, 16 * 2 ** 30, "16 ГБ", "16 GB"],
  ];
  for (const [format, value, uk, en] of cases) {
    inLang("uk", () => assert.equal(format(value), uk));
    inLang("en", () => assert.equal(format(value), en));
  }
});
