// Drop-down menus: a button that opens a list of choices, usable with the
// mouse and with the keyboard.
import { h, on } from "./dom.js";
import { icon } from "./icons.js";
import { closeAnimated } from "./motion.js";

/**
 * dropdown(button, items, { align }) returns the button wrapped with its menu.
 * items() is called every time the menu opens and returns
 * [{ label, lead, active, run }]; null draws a separator line. An item with
 * "active" set (true or false) is one of several choices, and the active one
 * gets a check mark.
 */
export function dropdown(btn, items, { align = "right" } = {}) {
  let menu = null;
  const wrap = h("div", { class: "menu-wrap" }, btn);
  btn.setAttribute("aria-haspopup", "menu");
  btn.setAttribute("aria-expanded", "false");

  const close = (refocus) => {
    if (!menu) return;
    closeAnimated(menu);
    menu = null;
    btn.classList.remove("open");
    btn.setAttribute("aria-expanded", "false");
    document.removeEventListener("pointerdown", outside, true);
    window.removeEventListener("blur", close);
    if (refocus) btn.focus({ preventScroll: true });
  };
  const outside = (e) => { if (!wrap.contains(e.target)) close(); };

  const open = (last) => {
    const list = items();
    menu = h("div", { class: `menu ${align}`, role: "menu", onkeydown: onKey }, list.map((it) => (it === null
      ? h("div", { class: "menu-sep", role: "separator" })
      : h("button", {
        class: `menu-item ${it.active ? "active" : ""}`, type: "button", tabindex: "-1",
        role: it.active === undefined ? "menuitem" : "menuitemradio", "aria-checked": it.active === undefined ? undefined : String(it.active),
        onpointermove: (e) => e.currentTarget.focus({ preventScroll: true }),
        onclick: () => { close(true); it.run(); },
      }, it.lead, h("span", { class: "menu-label" }, it.label), it.active ? icon("check", 14) : null))));
    wrap.appendChild(menu);
    btn.classList.add("open");
    btn.setAttribute("aria-expanded", "true");
    const all = [...menu.querySelectorAll(".menu-item")];
    (last ? all[all.length - 1] : menu.querySelector(".active") || all[0])?.focus({ preventScroll: true });
    document.addEventListener("pointerdown", outside, true);
    window.addEventListener("blur", close);
  };

  const onKey = (e) => {
    const all = [...menu.querySelectorAll(".menu-item")];
    const i = all.indexOf(document.activeElement);
    const to = { ArrowDown: (i + 1) % all.length, ArrowUp: (i - 1 + all.length) % all.length, Home: 0, End: all.length - 1 }[e.key];
    if (to !== undefined) all[to].focus();
    else if (e.key === "Escape") close(true);
    else if (e.key === "Tab") { close(); return; }
    else if (e.key.length === 1 && e.key !== " " && !e.ctrlKey && !e.metaKey && !e.altKey) {
      // type the first letter to jump to the next item that starts with it
      const next = [...all.slice(i + 1), ...all.slice(0, i + 1)].find((x) => x.textContent.trim().toLowerCase().startsWith(e.key.toLowerCase()));
      next?.focus();
    } else return;
    e.preventDefault();
    e.stopPropagation();
  };

  on(btn, "click", () => (menu ? close() : open()));
  on(btn, "keydown", (e) => {
    if (menu || (e.key !== "ArrowDown" && e.key !== "ArrowUp")) return;
    e.preventDefault();
    open(e.key === "ArrowUp");
  });
  return wrap;
}
