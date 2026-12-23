import test from "node:test";
import assert from "node:assert/strict";
import { installFakeDom } from "./fakedom.mjs";

const document = installFakeDom();
const { patch, mount, hold, on, append } = await import("../static/js/morph.js");

function h(tag, attrs, ...children) {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs || {})) k === "onclick" ? on(el, "click", v) : el.setAttribute(k, v);
  append(el, children);
  return el;
}
function page(...children) {
  const root = document.createElement("div");
  document.body.appendChild(root);
  return patch(root, ...children);
}
const row = (key, text = key) => h("tr", { "data-key": key }, h("td", null, text));
const texts = (el) => el.childNodes.map((c) => c.textContent);

test("an unchanged page is not touched at all", () => {
  const view = () => h("div", { class: "card" }, h("h3", null, "Title"), "text", h("ul", null, h("li", null, "1"), h("li", null, "2")));
  const root = page(view());
  const card = root.childNodes[0];
  root.changes = card.changes = 0;
  patch(root, view());
  assert.equal(root.childNodes[0], card);
  assert.equal(root.changes + card.changes, 0);
});

test("texts and attributes change in place", () => {
  const root = page(h("span", { class: "pill ok", title: "x" }, "Running"));
  const pill = root.childNodes[0];
  patch(root, h("span", { class: "pill bad" }, "Failed"));
  assert.equal(root.childNodes[0], pill);
  assert.deepEqual([pill.getAttribute("class"), pill.getAttribute("title"), pill.textContent], ["pill bad", null, "Failed"]);
});

test("rows keep their identity when others come, go and move", () => {
  const root = page(["a", "b", "c", "d"].map((k) => row(k)));
  const [a, b, c, d] = root.childNodes;
  patch(root, ["new", "d", "b", "c"].map((k) => row(k)));
  assert.deepEqual(texts(root), ["new", "d", "b", "c"]);
  assert.deepEqual(root.childNodes.slice(1), [d, b, c]);
  assert.equal(a.parentNode, null);
});

test("removing the first row does not move the others", () => {
  const root = page(["a", "b", "c", "d"].map((k) => row(k)));
  root.changes = 0;
  patch(root, ["b", "c", "d"].map((k) => row(k)));
  assert.equal(root.changes, 1);
});

test("rows with the same key are all shown", () => {
  const root = page([row("x", "1"), row("x", "2")]);
  patch(root, [row("x", "3"), row("x", "4"), row("x", "5")]);
  assert.deepEqual(texts(root), ["3", "4", "5"]);
});

test("rows with the same key keep their places, so that they do not flash on every update", () => {
  const root = page([row("x", "1"), row("x", "2"), row("y", "3")]);
  const [first, second, y] = root.childNodes;
  root.changes = 0;
  patch(root, [row("x", "1"), row("x", "2"), row("y", "3")]);
  assert.deepEqual(root.childNodes.slice(), [first, second, y]);
  assert.equal(root.changes, 0);
  patch(root, [row("x", "1"), row("y", "3")]);
  assert.deepEqual(root.childNodes.slice(), [first, y]);
});

test("a different key replaces the element", () => {
  const root = page(h("div", { "data-key": "overview" }, "one"));
  const old = root.childNodes[0];
  patch(root, h("div", { "data-key": "history" }, "two"));
  assert.notEqual(root.childNodes[0], old);
  assert.deepEqual(texts(root), ["two"]);
});

test("a notice that appears and disappears leaves its neighbours alone", () => {
  const view = (busy) => [h("div", { class: "head" }, "head"), busy ? h("div", { class: "banner" }, "updating") : null, h("div", { class: "tabs" }, "tabs"), h("div", { class: "body" }, "body")];
  const root = page(view(false));
  const [head, tabs, body] = root.childNodes;
  patch(root, view(true));
  assert.deepEqual(texts(root), ["head", "updating", "tabs", "body"]);
  assert.deepEqual([root.childNodes[0], root.childNodes[2], root.childNodes[3]], [head, tabs, body]);
  patch(root, view(false));
  assert.deepEqual(root.childNodes, [head, tabs, body]);
});

test("a kept node stays in the page while it is redrawn", () => {
  const chart = h("canvas");
  chart._keep = true;
  const view = (n) => h("div", { class: "page" }, h("p", null, n), h("section", null, chart), h("footer", null, n));
  const root = page(view("1"));
  const section = root.childNodes[0].childNodes[1];
  section.changes = 0;
  patch(root, view("2"));
  assert.equal(section.childNodes[0], chart);
  assert.equal(section.changes, 0, "never detached");
  assert.equal(root.textContent, "22");
});

test("a kept node can move to another place, or into replaced content", () => {
  const chart = h("canvas");
  chart._keep = true;
  const root = page(h("div", { "data-key": "a" }, chart), h("p", null, "x"));
  patch(root, h("div", { "data-key": "b" }, "fresh", chart), h("p", null, "x"));
  assert.equal(chart.parentNode.getAttribute("data-key"), "b");
  assert.equal(chart.isConnected, true);
  patch(root, h("p", null, "x"));
  assert.equal(chart.isConnected, false);
});

test("a kept node takes its own place instead of changing a similar one", () => {
  const root = page(h("div", { class: "card" }, "old"));
  const chart = h("div", { class: "card" }, "chart");
  chart._keep = true;
  patch(root, chart);
  assert.equal(root.childNodes[0], chart);
  assert.equal(root.childNodes.length, 1);
});

test("mount puts kept nodes back as well", () => {
  const chart = h("canvas");
  chart._keep = true;
  const root = page(chart);
  mount(root, h("div", null, chart));
  assert.equal(chart.parentNode.nodeName, "DIV");
  assert.equal(chart.isConnected, true);
});

test("handlers follow the latest state", () => {
  const clicks = [];
  const root = page(h("button", { onclick: () => clicks.push(1) }, "+"));
  const btn = root.childNodes[0];
  patch(root, h("button", { onclick: () => clicks.push(2) }, "+"));
  btn.click();
  patch(root, h("button", null, "+"));
  btn.click();
  assert.deepEqual(clicks, [2]);
});

test("an element on hold catches up when it is released", () => {
  const root = page(h("button", { class: "btn" }, "Scale to 2"));
  const btn = root.childNodes[0];
  const release = hold(btn);
  patch(root, h("button", { class: "btn" }, "Scale to 3"));
  patch(root, h("button", { class: "btn" }, "Scale to 4"));
  assert.equal(btn.textContent, "Scale to 2");
  release();
  assert.equal(btn.textContent, "Scale to 4");
  assert.equal(root.childNodes[0], btn);
});

test("random lists always end up as asked", () => {
  let seed = 7;
  const rnd = (n) => (seed = (seed * 1103515245 + 12345) % 2147483648) % n;
  const root = page();
  for (let round = 0; round < 300; round++) {
    const want = Array.from({ length: rnd(9) }, (_, i) => (rnd(3) ? row(`k${rnd(12)}-${i % 2}`) : h(["p", "div"][rnd(2)], { class: `c${rnd(3)}` }, `t${rnd(5)}`)));
    const expected = want.map((n) => `${n.nodeName}:${n.getAttribute("class")}:${n.getAttribute("data-key")}:${n.textContent}`);
    patch(root, want);
    assert.deepEqual(root.childNodes.map((n) => `${n.nodeName}:${n.getAttribute("class")}:${n.getAttribute("data-key")}:${n.textContent}`), expected, `round ${round}`);
  }
});
