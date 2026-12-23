import test from "node:test";
import assert from "node:assert/strict";
import { score, rank, marks } from "../static/js/search.js";

const item = (label, group = "Apps", hint = "") => ({ label, group, hint });

test("the start of a name beats the middle of it, and that beats a hint", () => {
  const web = score(item("web"), "web"), webApi = score(item("web-api"), "web"), myWeb = score(item("my-web"), "web");
  const cobweb = score(item("cobweb"), "web"), hint = score(item("api", "Apps", "web"), "web");
  assert.ok(web > webApi && webApi > myWeb && myWeb > cobweb && cobweb > hint && hint > 0);
  assert.equal(score(item("api"), "web"), 0);
});

test("all words must match, in any order", () => {
  assert.ok(score(item("web-api"), "api web") > 0);
  assert.equal(score(item("web-api"), "web zzz"), 0);
});

test("different apostrophes are the same letter", () => {
  assert.ok(score(item("Комп’ютери"), "комп'ю") > 0);
});

test("groups stay together and the best one comes first", () => {
  const all = [item("Settings", "Pages"), item("a-shop", "Apps"), item("shop", "Apps"), item("shop-1", "Pods"), item("shop", "Services")];
  const found = rank(all, "shop").map((x) => `${x.group}/${x.label}`);
  assert.deepEqual(found, ["Apps/shop", "Apps/a-shop", "Services/shop", "Pods/shop-1"]);
  assert.equal(rank(all, "  "), all, "an empty query keeps everything in its order");
});

test("marks show what matched", () => {
  assert.deepEqual(marks("my-Web-api", "web"), [["my-", false], ["Web", true], ["-api", false]]);
  assert.deepEqual(marks("shop", ""), [["shop", false]]);
  assert.equal(marks("web-api", "api we").map(([s]) => s).join(""), "web-api");
});
