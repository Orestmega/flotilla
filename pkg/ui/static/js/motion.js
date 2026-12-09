// Motion: small, quiet animations for the dashboard.
//
// Pages are re-rendered with patch() on every live update, so CSS entrance
// animations would replay every few seconds. Instead, content is animated
// with the Web Animations API once, when a page or a tab appears, and later
// patches leave it alone. Everything is skipped when the user prefers
// reduced motion.

const reduced = () => matchMedia("(prefers-reduced-motion: reduce)").matches;
const EASE = "cubic-bezier(.2, .8, .2, 1)";

// Blocks that rise into place one after another when a page opens.
const BLOCKS = [
  ".page-head", ".hero", ".banner", ".stat-card", ".summary", ".totals", ".toolbar",
  ".card", ".table-wrap", ".cards > *", ".templates > *", ".empty", ".grant", ".rule",
].join(", ");
// Rows inside lists and tables follow their container a little later.
const ROWS = "tbody > tr, .event-item, .node-row";
const MAX_ROWS = 14;
const ENTER_WINDOW = 1500; // ms after a page opens during which late content still animates

const seen = new WeakSet();

function once(el, keyframes, options) {
  if (seen.has(el)) return;
  seen.add(el);
  el.animate(keyframes, { fill: "backwards", easing: EASE, ...options });
}

function enter(scope, page) {
  // Do not animate blocks nested in another animated block (a card inside a
  // card) — the outer one already carries them.
  const blocks = [...scope.querySelectorAll(BLOCKS)];
  if (scope.matches?.(BLOCKS)) blocks.unshift(scope);
  for (const el of blocks) {
    if (seen.has(el) || el.closest(".map")) continue;
    const parent = el.parentElement?.closest(BLOCKS);
    if (parent && parent !== el && blocks.includes(parent)) continue;
    const i = Math.min(page._step++, 10);
    once(el, [{ opacity: 0, transform: "translateY(8px)" }, { opacity: 1, transform: "none" }], { duration: 380, delay: i * 40 });
  }

  // table rows, event lines, node rows
  const groups = new Map();
  for (const row of scope.querySelectorAll(ROWS)) {
    const list = row.parentElement;
    if (!groups.has(list)) groups.set(list, []);
    groups.get(list).push(row);
  }
  for (const rows of groups.values()) {
    rows.slice(0, MAX_ROWS).forEach((row, i) =>
      once(row, [{ opacity: 0, transform: "translateX(-6px)" }, { opacity: 1, transform: "none" }], { duration: 320, delay: 120 + i * 28 }));
  }

  // meters and progress bars grow from the left
  for (const bar of scope.querySelectorAll(".bar > div, .map-meter-bar > span")) {
    once(bar, [{ transform: "scaleX(0)" }, { transform: "scaleX(1)" }], { duration: 700, delay: 200, fill: "backwards" });
  }
  // readiness dots light up one by one
  scope.querySelectorAll(".progress").forEach((p) =>
    [...p.children].forEach((dot, i) =>
      once(dot, [{ transform: "scale(0)", opacity: 0 }, { transform: "scale(1)", opacity: 1 }], { duration: 260, delay: 260 + i * 45, easing: "cubic-bezier(.2, 1.6, .4, 1)" })));

  // charts and sparklines draw from left to right
  for (const svg of scope.querySelectorAll(".chart-svg, .spark")) {
    once(svg, [{ clipPath: "inset(0 100% 0 0)" }, { clipPath: "inset(0 0 0 0)" }], { duration: 900, delay: 150, easing: "cubic-bezier(.4, 0, .2, 1)" });
  }

  // big numbers count up
  for (const v of scope.querySelectorAll(".stat-value")) countUp(v);
}

function countUp(el) {
  if (seen.has(el)) return;
  seen.add(el);
  const node = [...el.childNodes].find((n) => n.nodeType === 3 && /^\s*\d+\s*$/.test(n.nodeValue));
  if (!node) return;
  const target = parseInt(node.nodeValue, 10);
  if (!target) return;
  const start = performance.now();
  const duration = Math.min(900, 400 + target * 25);
  let written = "0";
  node.nodeValue = written;
  const step = (now) => {
    if (node.nodeValue !== written) return; // a live update wrote the real value: stop
    const k = Math.min(1, (now - start) / duration);
    written = String(Math.round(target * (1 - Math.pow(1 - k, 3))));
    node.nodeValue = written;
    if (k < 1) requestAnimationFrame(step);
  };
  requestAnimationFrame(step);
}

/** Watch the app for pages (and tab bodies, which are pages too) appearing. */
export function initMotion(root) {
  if (!root || typeof root.animate !== "function") return;
  new MutationObserver((records) => {
    if (reduced()) return;
    const now = performance.now();
    for (const r of records) {
      for (const node of r.addedNodes) {
        if (node.nodeType !== 1) continue;
        const page = node.classList.contains("page") ? node : node.closest(".page");
        if (!page) {
          // a whole page added inside another element (e.g. layout mount)
          node.querySelectorAll?.(".page").forEach((p) => { p._enterUntil = now + ENTER_WINDOW; p._step = 0; enter(p, p); });
          continue;
        }
        if (node === page) {
          page._enterUntil = now + ENTER_WINDOW;
          page._step = 0;
          enter(page, page);
        } else if (page._enterUntil > now) {
          // content that a page renders after loading its data
          const outer = page.parentElement?.closest(".page");
          if (outer?._enterUntil > now && !page._enterUntil) { page._enterUntil = outer._enterUntil; page._step = outer._step; }
          enter(node, page);
        }
      }
    }
  }).observe(root, { childList: true, subtree: true });
}

/**
 * Run a DOM change inside a view transition when the browser has them.
 * With origin {x, y} the new state is revealed as a growing circle from that
 * point (used for the theme switch); otherwise the two states cross-fade.
 */
export function transition(change, origin) {
  if (!document.startViewTransition || reduced()) {
    const res = change();
    return Promise.resolve(res);
  }
  const html = document.documentElement;
  if (origin) html.classList.add("vt-reveal");
  const vt = document.startViewTransition(change);
  if (origin) {
    vt.ready.then(() => {
      const r = Math.hypot(Math.max(origin.x, innerWidth - origin.x), Math.max(origin.y, innerHeight - origin.y));
      html.animate({ clipPath: [`circle(0px at ${origin.x}px ${origin.y}px)`, `circle(${r}px at ${origin.x}px ${origin.y}px)`] },
        { duration: 520, easing: "cubic-bezier(.4, 0, .2, 1)", pseudoElement: "::view-transition-new(root)" });
    }).catch(() => {});
  }
  vt.finished.finally(() => html.classList.remove("vt-reveal"));
  return vt.updateCallbackDone;
}

/** Switch the colour theme; animated from the clicked point when given. */
export function applyTheme(theme, origin) {
  const html = document.documentElement;
  if (html.dataset.theme === theme) return Promise.resolve();
  const set = () => {
    html.dataset.theme = theme;
    localStorage.setItem("flotilla.theme", theme);
  };
  if (!document.startViewTransition && !reduced()) {
    // no view transitions: let colours glide instead of jumping
    html.classList.add("theme-fade");
    setTimeout(() => html.classList.remove("theme-fade"), 400);
  }
  return transition(set, origin);
}

/** The point at the centre of an event's target, for applyTheme. */
export function originOf(e) {
  const el = e?.currentTarget;
  if (!el?.getBoundingClientRect) return undefined;
  const r = el.getBoundingClientRect();
  return { x: r.left + r.width / 2, y: r.top + r.height / 2 };
}

/** Close an overlay with a short exit animation, then remove it. */
export function closeAnimated(el, done) {
  if (reduced() || !el.isConnected) { el.remove(); done?.(); return; }
  el.classList.add("closing");
  let finished = false;
  const finish = () => { if (finished) return; finished = true; el.remove(); done?.(); };
  el.addEventListener("animationend", (e) => { if (e.target === el) finish(); });
  setTimeout(finish, 220);
}
