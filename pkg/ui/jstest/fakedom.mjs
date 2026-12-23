// The few parts of the DOM that morph.js needs, so that its logic can be
// tested without a browser or any dependencies.
class FakeNode {
  constructor(type, name) { this.nodeType = type; this.nodeName = name; this.childNodes = []; this.parentNode = null; this.namespaceURI = "html"; }
  get firstChild() { return this.childNodes[0] || null; }
  get nextSibling() { const s = this.parentNode?.childNodes; return s ? s[s.indexOf(this) + 1] || null : null; }
  get isConnected() { return this === globalThis.document.body || Boolean(this.parentNode?.isConnected); }
  get textContent() { return this.nodeType === 3 ? this.nodeValue : this.childNodes.map((c) => c.textContent).join(""); }
  removeChild(c) {
    const i = this.childNodes.indexOf(c);
    if (i < 0) throw new Error("not a child");
    this.childNodes.splice(i, 1);
    c.parentNode = null;
    this.changes = (this.changes || 0) + 1;
    return c;
  }
  insertBefore(n, ref) {
    if (n.nodeType === 11) { for (const c of [...n.childNodes]) this.insertBefore(c, ref); return n; }
    n.parentNode?.removeChild(n);
    const i = ref ? this.childNodes.indexOf(ref) : this.childNodes.length;
    if (i < 0) throw new Error("not a child");
    this.childNodes.splice(i, 0, n);
    n.parentNode = this;
    this.changes = (this.changes || 0) + 1;
    return n;
  }
  appendChild(n) { return this.insertBefore(n, null); }
  replaceChild(n, o) { this.insertBefore(n, o); return this.removeChild(o); }
  replaceWith(n) { this.parentNode.replaceChild(n, this); }
  replaceChildren(...ns) { for (const c of [...this.childNodes]) this.removeChild(c); for (const n of ns) this.appendChild(n); }
}

class FakeElement extends FakeNode {
  constructor(tag) { super(1, tag.toUpperCase()); this.tagName = this.nodeName; this.attrs = new Map(); this.listeners = {}; }
  get attributes() { return [...this.attrs].map(([name, value]) => ({ name, value })); }
  getAttribute(k) { return this.attrs.has(k) ? this.attrs.get(k) : null; }
  setAttribute(k, v) { this.attrs.set(k, String(v)); }
  hasAttribute(k) { return this.attrs.has(k); }
  removeAttribute(k) { this.attrs.delete(k); }
  addEventListener(type, fn) { (this.listeners[type] ||= []).push(fn); }
  click() { (this.listeners.click || []).forEach((fn) => fn({ type: "click" })); }
}

export function installFakeDom() {
  const text = (type, name) => (v) => Object.assign(new FakeNode(type, name), { nodeValue: v });
  const document = {
    body: new FakeElement("body"), activeElement: null,
    createElement: (tag) => new FakeElement(tag),
    createTextNode: text(3, "#text"), createComment: text(8, "#comment"),
    createDocumentFragment: () => new FakeNode(11, "#document-fragment"),
    createTreeWalker(root) {
      const all = [];
      (function walk(n) { for (const c of n.childNodes) { if (c.nodeType === 8) all.push(c); walk(c); } })(root);
      let i = -1;
      return { nextNode: () => all[++i] || null, get currentNode() { return all[i]; } };
    },
  };
  Object.assign(globalThis, { document, Node: FakeNode, NodeFilter: { SHOW_COMMENT: 128 } });
  return document;
}
