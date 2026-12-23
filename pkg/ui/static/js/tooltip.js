// Tooltips. One small element shows the data-tip text of whatever the mouse or
// the keyboard focus is on; h() turns every title into data-tip. Texts cut off
// with "..." (class "clip") show themselves in full.

const SHOW_AFTER = 380; // ms over an element before its tooltip appears
const STAY_WARM = 500; // moving on to the next element within this time shows its tooltip at once
const GAP = 8;

let tip = null;
let target = null;
let waiting = null; // the element whose tooltip comes next
let timer = null;
let watcher = null;
let hiddenAt = -Infinity;

/** The element that has something to say at this point of the page, if any. */
function speaker(el) {
  const found = el?.closest?.("[data-tip], .clip");
  if (!found) return null;
  return textOf(found) ? found : speaker(found.parentElement);
}

function textOf(el) {
  if (el.dataset.tip) return el.dataset.tip;
  return el.scrollWidth > el.clientWidth ? el.textContent : "";
}

function place() {
  const r = target.getBoundingClientRect();
  const below = r.top < tip.offsetHeight + GAP + 4;
  const x = Math.min(Math.max(r.left + r.width / 2, tip.offsetWidth / 2 + 8), innerWidth - tip.offsetWidth / 2 - 8);
  tip.dataset.side = below ? "below" : "above";
  tip.style.left = `${x}px`;
  tip.style.top = `${below ? r.bottom + GAP : r.top - tip.offsetHeight - GAP}px`;
}

function show(el) {
  target = el;
  tip.textContent = textOf(el);
  tip.classList.add("on");
  place();
  if (el.textContent.trim()) el.setAttribute("aria-describedby", tip.id);
  // The page may update under the tooltip: follow the text, or leave with the element.
  clearInterval(watcher);
  watcher = setInterval(() => {
    const text = target?.isConnected ? textOf(target) : "";
    if (!text) hide();
    else if (text !== tip.textContent) { tip.textContent = text; place(); }
  }, 300);
}

function hide() {
  clearTimeout(timer);
  timer = waiting = null;
  if (!target) return;
  if (target.getAttribute("aria-describedby") === tip.id) target.removeAttribute("aria-describedby");
  clearInterval(watcher);
  target = null;
  hiddenAt = performance.now();
  tip.classList.remove("on");
}

function consider(el, delay) {
  const next = speaker(el);
  if (next === target && next) return;
  const warm = target || performance.now() - hiddenAt < STAY_WARM;
  hide();
  waiting = next;
  if (next) timer = setTimeout(show, warm ? 40 : delay, next);
}

export function initTooltips() {
  tip = document.createElement("div");
  tip.id = "tip";
  tip.setAttribute("role", "tooltip");
  document.body.appendChild(tip);
  document.addEventListener("pointerover", (e) => { if (e.pointerType !== "touch") consider(e.target, SHOW_AFTER); });
  document.addEventListener("focusin", (e) => { if (e.target.matches?.(":focus-visible")) consider(e.target, 150); });
  document.addEventListener("focusout", hide);
  document.addEventListener("pointerdown", hide, true);
  document.addEventListener("keydown", (e) => { if (e.key === "Escape") hide(); }, true);
  document.documentElement.addEventListener("pointerleave", hide);
  // Only scrolling that moves the element itself: a log scrolls all the time while it grows.
  window.addEventListener("scroll", (e) => { if (e.target.contains(target || waiting)) hide(); }, { capture: true, passive: true });
  window.addEventListener("blur", hide);
}
