// Updating the page in place. Views build their whole content anew on every
// live update; patch() then changes only what is different on screen. This
// module has no imports, so it can be tested with plain Node (pkg/ui/jstest).

/** append(el, children) adds nodes, texts and nested lists of them; null and false are skipped. */
export function append(el, children) {
  for (const c of children) {
    if (c === null || c === undefined || c === false || c === true) continue;
    if (Array.isArray(c)) append(el, c);
    else if (!(c instanceof Node)) el.appendChild(document.createTextNode(String(c)));
    else el.appendChild(c._keep && c.isConnected ? standIn(c) : c);
  }
}

// A kept node (a live chart, a log) that is on screen must not be torn out of
// the page just because the page's next state is being built: that would drop
// its focus, selection and running animations. A comment stands in for it
// until the new state is put in place.
let standIns = 0;
function standIn(node) {
  const c = document.createComment("");
  c._for = node;
  standIns++;
  return c;
}

/** Put the kept nodes where their stand-ins are, anywhere inside root. */
export function settle(root) {
  if (!standIns) return root;
  const walker = document.createTreeWalker(root, NodeFilter.SHOW_COMMENT);
  const found = [];
  while (walker.nextNode()) if (walker.currentNode._for) found.push(walker.currentNode);
  for (const c of found) {
    c.replaceWith(c._for);
    standIns--;
  }
  return root;
}

/** Replace the content of el. */
export function mount(el, ...children) {
  const fresh = document.createDocumentFragment();
  append(fresh, children);
  el.replaceChildren(settle(fresh));
  return el;
}

/**
 * on(el, "click", fn) — attach an event handler that can be swapped later.
 * The real listener only dispatches to el._on[type], so patch() can move
 * handlers from a freshly rendered element onto the element already on screen.
 */
export function on(el, type, fn) {
  if (!el._on) el._on = {};
  if (!(type in el._on)) el.addEventListener(type, (e) => el._on[type]?.(e));
  el._on[type] = fn;
}

/**
 * patch(el, ...children) — like mount(), but updates the existing DOM in
 * place instead of replacing it. Unchanged elements stay, so live pages do
 * not flicker, keep their scroll position, hover state and animations.
 *
 * Special markers:
 *   node._keep = true    the exact node is reused across renders (logs, charts)
 *   data-key="x"         the element's identity among its siblings: it is found
 *                        again when rows move, and replaced when the key changes
 *   data-sig="x"         same signature: keep the old element untouched
 */
export function patch(el, ...children) {
  const fresh = document.createDocumentFragment();
  append(fresh, children);
  morphChildren(el, fresh);
  return el;
}

const keyOf = (n) => (n.nodeType === 1 ? n.getAttribute("data-key") : null);
const isFixed = (n) => n._keep || keyOf(n) !== null; // has a place of its own

function morphChildren(parent, fresh) {
  const next = [...fresh.childNodes];
  const keys = new Set(next.map(keyOf));
  const kept = new Set(next.map((n) => n._for));
  // What is gone for good leaves first, so that everything behind it stays put.
  const byKey = new Map(); // key -> elements; those that share a key keep their order
  for (const o of [...parent.childNodes]) {
    if (!isFixed(o)) continue;
    const key = keyOf(o);
    if (o._keep ? !kept.has(o) : !keys.has(key)) parent.removeChild(o);
    else if (!o._keep) byKey.set(key, [...(byKey.get(key) || []), o]);
  }

  let o = parent.firstChild; // everything before it is in its final state
  for (let i = 0; i < next.length; i++) {
    const n = next[i];
    if (n._for) {
      standIns--;
      if (o === n._for) o = o.nextSibling;
      else place(parent, n._for, o);
      continue;
    }
    if (n._keep) { // a kept node that was not on screen before
      parent.insertBefore(settle(n), o);
      continue;
    }
    const key = keyOf(n);
    if (key !== null) {
      const same = byKey.get(key)?.shift();
      if (same && sameKind(same, n)) {
        if (same === o) o = o.nextSibling;
        else place(parent, same, o);
        morphNode(same, n);
      } else parent.insertBefore(settle(n), o);
      continue;
    }
    // A block that appeared (e.g. a "rolling out" notice) or disappeared is
    // stepped around, instead of morphing every following sibling into its
    // neighbour, which would rebuild the rest of the page.
    const ahead = next[i + 1];
    while (o && !isFixed(o) && !similar(o, n) && !(ahead && !ahead._for && similar(o, ahead)) && o.nextSibling && !isFixed(o.nextSibling) && similar(o.nextSibling, n)) {
      const gone = o;
      o = o.nextSibling;
      parent.removeChild(gone);
    }
    if (!o || isFixed(o) || (!similar(o, n) && ahead && !ahead._for && similar(o, ahead))) parent.insertBefore(settle(n), o);
    else {
      const cur = o;
      o = o.nextSibling;
      if (sameKind(cur, n)) morphNode(cur, n);
      else parent.replaceChild(settle(n), cur);
    }
  }
  while (o) {
    const gone = o;
    o = o.nextSibling;
    parent.removeChild(gone);
  }
}

// moveBefore keeps focus, scroll positions and running animations.
function place(parent, node, before) {
  if (parent.moveBefore && parent.isConnected && node.isConnected) {
    try { return parent.moveBefore(node, before); } catch { /* not possible here: insert it the usual way */ }
  }
  parent.insertBefore(node, before);
}

// similar: same kind of node and, for elements, the same classes, i.e.
// very likely the same block of the page in its next state.
function similar(o, n) {
  return sameKind(o, n) && (o.nodeType !== 1 || o.getAttribute("class") === n.getAttribute("class"));
}

function sameKind(o, n) {
  if (o.nodeType !== n.nodeType || o.nodeName !== n.nodeName) return false;
  if (o.nodeType !== 1) return true;
  if (o.namespaceURI !== n.namespaceURI) return false;
  if (o.getAttribute("data-key") !== n.getAttribute("data-key")) return false;
  const so = o.getAttribute("data-sig"), sn = n.getAttribute("data-sig");
  return so === sn || (so === null && sn === null);
}

const FORM_TAGS = new Set(["INPUT", "TEXTAREA", "SELECT"]);

function morphNode(o, n) {
  if (o._hold) { o._later = n; return; } // see hold()
  if (o.nodeType !== 1) {
    if (o.nodeValue !== n.nodeValue) o.nodeValue = n.nodeValue;
    return;
  }
  if (o.hasAttribute("data-sig")) return; // identical signature: keep as is
  for (const a of [...o.attributes]) if (!n.hasAttribute(a.name)) o.removeAttribute(a.name);
  for (const a of n.attributes) if (o.getAttribute(a.name) !== a.value) o.setAttribute(a.name, a.value);
  if (FORM_TAGS.has(o.tagName)) {
    // never overwrite what the user is typing or choosing
    if (document.activeElement !== o) {
      if (o.type === "checkbox" || o.type === "radio") o.checked = n.checked;
    }
  } else if ("disabled" in n && o.disabled !== n.disabled) {
    o.disabled = n.disabled;
  }
  if (o._on) for (const type of Object.keys(o._on)) if (!n._on || !(type in n._on)) o._on[type] = null;
  if (n._on) for (const [type, fn] of Object.entries(n._on)) on(o, type, fn);
  morphChildren(o, n);
}

/**
 * hold(el) keeps an element as it is (busy, or showing feedback) while the
 * page around it is updated. The returned function lets go of it and brings
 * it up to date.
 */
export function hold(el) {
  el._hold = true;
  return () => {
    el._hold = false;
    const n = el._later;
    el._later = null;
    if (n) morphNode(el, n);
  };
}
