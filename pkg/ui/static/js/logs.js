// The log viewer: shows the log of one instance, or the merged log of an app,
// while it grows. logs-stream.js fetches the lines, logs-core.js understands
// them, and this module turns them into a page.
//
//   logViewer(pod)           a viewer for a page: { el, stop }
//   openLogs(pod)            the same in a dialog
//   logsTab(resource, name)  the "Logs" tab of an app
import { enc, get } from "./api.js";
import { button, copyText, emptyState, h, iconButton, modal, patch, toast } from "./dom.js";
import { t } from "./i18n.js";
import { translateServerText } from "./i18n-events.js";
import { icon } from "./icons.js";
import { PLAIN, levelTracker, look, matcher, parseLine, pickColor, plainText, shortName, splitAtHits } from "./logs-core.js";
import { openLog } from "./logs-stream.js";
import { beat } from "./motion.js";
import { appPods, pod, state, subscribe } from "./state.js";

const LIMIT = 5000; // lines in the page; older ones are dropped
const BLOCK = 100; // or a few more lines are one element of the list, and are dropped together
const SLICE = 5; // ms per frame for new lines; their layout takes about as long again
const LONGEST = 10_000; // characters of a line; an error in bundled code can quote all of it
const TAIL = 1000; // lines of history per instance
const COLORS = 7; // for instances: .pod-0 … .pod-6 in style.css

/** The log of one instance (a pod). */
const instanceLog = (name) => ({
  name,
  pod: name,
  tail: TAIL,
  url: (follow) => `/api/v1/pods/${enc(name)}/log?follow=${follow}&tail=${TAIL}`,
  file: `/api/v1/pods/${enc(name)}/log`,
  over: () => state.loaded && isOver(pod(name)),
});

/** The logs of all instances of an app in one stream: a browser opens at most
 *  six connections to a server, too few for one per instance. */
function appLog(resource, name) {
  const kind = { deployments: "Deployment", daemonsets: "DaemonSet", jobs: "Job" }[resource];
  const path = `/api/v1/${resource}/${enc(name)}/log`;
  const instances = appPods(name, kind).map((p) => p.metadata.name).sort();
  const tail = Math.max(100, Math.min(TAIL, Math.ceil(3 * TAIL / (instances.length || 1))));
  return { name, instances, tail, url: () => `${path}?follow=true&format=json&tail=${tail}`, file: path };
}

const isOver = (p) => !p || p.status.phase === "Succeeded" || p.status.phase === "Failed";

/**
 * <log-view> is a log with its tools. It reads the log while it is in the
 * document and stops when it is taken out, so a page only has to show it.
 */
class LogView extends (globalThis.HTMLElement ?? Object) { // tests of other modules load this one without a browser
  constructor(source) {
    super();
    this._keep = true; // see patch(): pages are drawn anew all the time, the log stays
    this.source = source;
    this.className = `log-viewer ${source.pod ? "" : "merged"}`;
    this.wrap = localStorage.getItem("flotilla.logs.wrap") !== "off";
    this.following = true; // stays at the newest line until the user scrolls up
    this.top = this.left = 0; // where the lines are scrolled to
    this.find = null; // the matcher of the search
    this.current = null; // the match that Enter leads on from: { line, hit }
    this.build();
  }

  // ---------------------------------------------------------- life cycle

  connectedCallback() {
    if (!this.log) this.reload();
    this.scroller.scrollTo(this.left, this.top); // moving an element can take it back to the start
  }

  disconnectedCallback() {
    queueMicrotask(() => { if (!this.isConnected) this.close(); }); // it was not just moved
  }

  close() {
    this.log?.close();
    this.unsubscribe?.();
    this.log = null;
  }

  /** Forgets everything and reads the log from the server. */
  reload() {
    this.close();
    this.instances = new Map(); // by name
    for (const name of this.source.instances || []) this.instance(name);
    this.opened = performance.now();
    this.clear(false);
    this.setState("connecting");
    this.log = openLog(this.source, {
      entries: (entries) => this.receive(entries),
      partial: (text) => { this.partial = text; this.update(); },
      state: (name, why) => this.setState(name, why),
    });
    this.known = this.outside();
    this.unsubscribe = subscribe(() => {
      this.drawChips(); // instances may have finished
      const known = this.outside();
      if (known === this.known) return;
      this.known = known;
      if (state.connected && !["ended", "gone", "denied"].includes(this.state)) setTimeout(() => this.log?.reopen(), 1000);
    });
  }

  /** What the log itself does not say but the dashboard knows: that the
   *  instance is over, and that the connection to the server was lost (then the
   *  one of the log is dead as well, although it may not have noticed). */
  outside() {
    return `${state.connected} ${this.source.over?.()}`;
  }

  setState(name, why = "") {
    this.state = name;
    this.why = translateServerText(why);
    this.status.className = `live log-status ${name === "live" ? "on" : name}`;
    this.status.lastChild.textContent = t("logs.state." + name);
    this.update();
  }

  // ---------------------------------------------------------- new lines

  instance(name) {
    let from = this.instances.get(name);
    if (!from) {
      const others = [...this.instances.values()];
      const short = shortName(name);
      from = {
        name,
        label: others.some((o) => o.label === short) ? name : short,
        color: pickColor(name, new Set(others.map((o) => o.color)), COLORS),
        shown: true,
        style: PLAIN, // a colour can last for several lines
        level: levelTracker(),
        received: 0,
        rows: 0, // lines in the page
        running: null, // not known yet
      };
      this.instances.set(name, from);
      this.drawChips();
    }
    return from;
  }

  receive(entries) {
    if (performance.now() - this.lastBeat > 3000) { // the dot next to "live" beats when something new arrives
      this.lastBeat = performance.now();
      beat(this.status.firstChild);
    }
    for (const { pod: name, line, event, message } of entries) {
      const from = this.instance(name);
      const next = event ? this.happened(from, event, message) : this.parse(from, line);
      if (next) this.queue.push(next);
    }
    // Lines that would be dropped before anybody saw them need no elements.
    // (In a hidden tab they pile up here, because it renders nothing.)
    if (this.queue.length > LIMIT) {
      this.queue.splice(0, this.queue.length - LIMIT);
      this.older.hidden = false;
    }
    this.update();
  }

  parse(from, raw) {
    let { text, parts, style } = parseLine(raw, from.style);
    const { level, starts } = from.level(text);
    if (text.length > LONGEST) ({ text, parts } = parseLine(raw.slice(0, LONGEST) + " …", from.style));
    from.style = style;
    // The server was asked for this many lines, so there are probably more.
    if (++from.received === this.source.tail && performance.now() - this.opened < 2000) this.older.hidden = false;
    return { from, text, parts, level, starts };
  }

  /** Events of a merged log become lines of their own if they are news. */
  happened(from, event, message) {
    const was = from.running;
    let text = "";
    if (event === "start") {
      from.running = true;
      if (was === false || (was === null && !this.source.instances.includes(from.name))) text = t("logs.joined");
    } else if (event === "end") {
      from.running = false;
      if (was !== false) text = t({ Failed: "logs.failed", Deleted: "logs.stopped" }[message] || "logs.finished");
    } else if (event === "error") {
      message = translateServerText(message);
      text = t("logs.unreadable", { why: message });
    }
    from.trouble = event === "error" ? message : "";
    this.drawChips();
    return text && { from, text, parts: [[text, PLAIN]], level: from.trouble ? "warn" : "", note: true };
  }

  // ---------------------------------------------------------- drawing

  update() {
    this.frame ||= requestAnimationFrame(() => {
      this.frame = 0;
      this.draw();
    });
  }

  draw() {
    // A program can print more at once than fits into a frame. And a log that
    // was just opened starts with its newest lines, the past comes after them.
    const start = performance.now(), inTime = () => performance.now() - start < SLICE;
    if (!this.list.firstChild && this.queue.length > BLOCK) this.past = this.queue.splice(0, this.queue.length - BLOCK);
    while (this.queue.length && inTime()) this.add(this.queue.splice(0, BLOCK / 2));
    if (this.past.length) this.steady(() => { while (this.past.length && inTime()) this.add(this.past.splice(-BLOCK), true); });
    this.drop();
    this.rest.hidden = !this.partial || Boolean(this.onlyProblems || (this.onlyHits && this.find));
    if (!this.rest.hidden) this.write({ el: this.rest, ...parseLine(this.partial.slice(0, LONGEST), this.instance(this.source.pod).style) });
    this.markHits();
    this.drawSearch();
    this.drawMessage();
    this.problems.lastChild.textContent = this.problemCount || "";
    this.jump.hidden = this.following;
    if (!this.following) this.jump.lastChild.textContent = this.unseen ? t("logs.new", { n: this.unseen }) : t("logs.newest");
    if (this.following && !this.selecting) this.scroller.scrollTop = this.scroller.scrollHeight;
    this.top = this.scroller.scrollTop;
    if (this.queue.length || this.past.length) this.update();
  }

  /** Adds lines at the end, or in front of all others. */
  add(lines, inFront = false) {
    let block = this.list.lastChild;
    const full = inFront || !block || block.lines.length >= BLOCK;
    if (full) block = Object.assign(h("div", { class: "log-block" }), { lines: [], find: this.find });
    block.lines.push(...lines);
    block.append(...lines.map((line) => this.row(line)));
    if (!inFront && !this.following) this.unseen += lines.filter((line) => !line.el.hidden).length;
    if (!full) return;
    if (inFront) this.list.prepend(block);
    else this.list.append(block);
    this.near.observe(block);
  }

  /** Drops the oldest lines. Somebody who is reading them gets more time. */
  drop() {
    const limit = this.following ? LIMIT : 2 * LIMIT, old = [];
    let count = this.past.length;
    for (const block of this.list.children) count += block.lines.length;
    if (count > limit) {
      count -= this.past.length;
      this.past = [];
    }
    for (const block of this.list.children) {
      if (count <= limit) break;
      count -= block.lines.length;
      old.push(block);
    }
    if (!old.length) return;
    const last = this.list.lastChild, at = this.following ? 0 : last.offsetTop;
    this.older.hidden = false;
    for (const block of old) {
      this.near.unobserve(block);
      block.remove();
    }
    if (!this.following) this.scroller.scrollTop += last.offsetTop - at; // the text on the screen stays there
    for (const line of old.flatMap((block) => block.lines)) {
      if (line.starts) this.problemCount--;
      if (--line.from.rows === 0 && line.from.running === false) this.instances.delete(line.from.name);
    }
    this.drawChips();
  }

  row(line) {
    line.hits = !line.note && this.find?.(line.text);
    line.el = document.createElement("div");
    line.el.className = `log-line ${line.level} ${line.note ? "note" : ""}`;
    line.el.hidden = !this.shows(line);
    if (!this.source.pod) {
      const label = document.createElement("span");
      label.className = `log-pod pod-${line.from.color}`;
      label.dataset.tip = line.from.name;
      label.textContent = line.from.label;
      line.el.append(label);
    }
    this.write(line);
    line.from.rows++;
    if (line.starts) this.problemCount++;
    return line.el;
  }

  /** Writes the text of a line, as text nodes and never as HTML: a program can
   *  print anything. Matches of the search are marked. */
  write(line) {
    const nodes = splitAtHits(line.parts, line.hits).map(([text, style, hit]) => {
      if (style === PLAIN && hit < 0) return text;
      let el = styled(style);
      if (hit >= 0) {
        const mark = document.createElement("mark");
        if (line === this.current?.line && hit === this.current.hit) mark.className = "on";
        mark.textContent = text;
        if (style === PLAIN) return mark;
        el.append(mark);
      } else {
        el.textContent = text;
      }
      return el;
    });
    const label = !this.source.pod && line.el.firstChild;
    line.el.replaceChildren(...(label ? [label] : []), ...nodes);
    line.marked = Boolean(line.hits);
  }

  /** Marks the matches in the blocks that are on the screen or close to it.
   *  For a search that matches everything, all blocks would take too long. */
  markHits() {
    for (const block of this.list.children) {
      if (block.find === this.find || !block.classList.contains("near")) continue;
      block.find = this.find;
      for (const line of block.lines) if (line.hits || line.marked) this.write(line);
    }
  }

  /** Says why there is nothing to see. */
  drawMessage() {
    const lines = this.lines();
    this.empty.hidden = Boolean(this.partial) || lines.some((line) => !line.el.hidden);
    if (this.empty.hidden) return;
    const say = (...args) => patch(this.empty, emptyState(...args));
    if (lines.length) say("filter", t("logs.filtered"), "", button(t("logs.showAll"), () => this.showAll(), "small"));
    else if (this.state === "connecting") patch(this.empty, h("span", { class: "spinner" }));
    else if (this.state === "denied") say("lock", t("logs.deniedTitle"), t("logs.deniedText"));
    else if (this.state === "gone") say("terminal", t("logs.goneTitle"), t("logs.goneText"));
    else if (this.cleared) say("terminal", t("logs.clearedTitle"), t("logs.clearedText"), button(t("logs.reload"), () => this.reload(), "small"));
    else if (this.state === "waiting") say("clock", t("logs.waitingTitle"), t("logs.waitingText"));
    else if (this.state === "lost") say("alert", t("logs.lostTitle"), this.why || t("logs.lostText"));
    else if (this.state === "ended") say("terminal", t("logs.endedTitle"), t("logs.empty"));
    else say("terminal", t("logs.liveTitle"), t("logs.liveText"));
  }

  // ---------------------------------------------------------- scrolling

  scrolled() {
    const { scrollTop, scrollLeft, scrollHeight, clientHeight } = this.scroller;
    const below = scrollHeight - scrollTop - clientHeight;
    // On the way down it is enough to come close: the end moves on meanwhile.
    if (below < 4 || (below < 50 && scrollTop > this.top)) this.follow(true);
    // Lines below the screen do not mean that the user left the end. Going up does.
    else if (scrollTop < this.top - 1) this.follow(false);
    this.top = scrollTop;
    this.left = scrollLeft;
  }

  follow(on) {
    if (on === this.following) return;
    this.following = on;
    this.unseen = 0;
    this.update();
  }

  /** Runs change() without moving what the user is looking at: the current
   *  match if it is on the screen, otherwise the first line there. */
  steady(change) {
    if (this.following && !this.current) return change();
    const view = this.scroller.getBoundingClientRect();
    const at = (line) => line.el.getBoundingClientRect();
    const inView = (line) => !line.el.hidden && at(line).bottom > view.top && at(line).top < view.bottom;
    const lines = this.lines(), match = this.current?.line;
    let i = match && !match.el.hidden && inView(match) ? lines.indexOf(match) : -1;
    if (i < 0 && !this.following) i = lines.findIndex(inView);
    const before = i < 0 ? 0 : at(lines[i]).top;
    change();
    if (i < 0) return;
    const there = (line) => line.el.isConnected && !line.el.hidden;
    const line = lines.slice(i).find(there) || lines.slice(0, i).findLast(there);
    if (line) this.scroller.scrollTop += at(line).top - before;
    this.top = Infinity; // whether this is still the end does not depend on where it was before
    this.scrolled();
  }

  // ---------------------------------------------------------- search and filters

  lines() {
    return [...this.list.children].flatMap((block) => block.lines);
  }

  shows(line) {
    return line.from.shown && (!this.onlyProblems || Boolean(line.level)) && (!this.onlyHits || !this.find || Boolean(line.hits));
  }

  filter() {
    this.steady(() => {
      for (const line of this.lines()) line.el.hidden = !this.shows(line);
    });
    this.update();
  }

  search(query) {
    if (this.field.value !== query) this.field.value = query;
    this.find = matcher(query);
    this.current = null;
    for (const line of this.lines()) line.hits = !line.note && this.find?.(line.text);
    if (this.onlyHits) this.filter();
    this.go(0);
    this.asked = true;
    this.update();
  }

  /** Goes to the next match (1), the previous one (-1), or to the first one
   *  that is on the screen or was above it (0). */
  go(step) {
    const lines = this.lines().filter((line) => line.hits && !line.el.hidden);
    if (!lines.length) return;
    const last = this.current;
    let i = lines.indexOf(last?.line), hit = 0;
    if (i < 0) {
      const { top } = this.scroller.getBoundingClientRect();
      i = lines.findIndex((line) => line.el.getBoundingClientRect().top >= top);
      if (i < 0) i = lines.length - 1;
    } else {
      hit = last.hit + step;
      if (hit < 0) hit = lines[i = (i || lines.length) - 1].hits.length - 1;
      else if (hit >= lines[i].hits.length) [i, hit] = [(i + 1) % lines.length, 0];
    }
    this.current = { line: lines[i], hit };
    if (last) this.write(last.line);
    this.write(lines[i]);
    this.reveal(lines[i].el.querySelector("mark.on"));
    this.asked = true;
    this.update();
  }

  reveal(el) {
    const view = this.scroller.getBoundingClientRect(), at = el.getBoundingClientRect();
    if (at.top < view.top + 8 || at.bottom > view.bottom - 8) this.scroller.scrollTop += at.top - view.top - view.height / 2;
    if (at.left < view.left + 80 || at.right > view.right - 20) this.scroller.scrollLeft += at.left - view.left - view.width / 2;
    this.scrolled();
  }

  drawSearch() {
    this.classList.toggle("searching", Boolean(this.find));
    if (!this.find) return;
    let n = 0, i = 0;
    for (const line of this.lines()) {
      if (!line.hits || line.el.hidden) continue;
      if (line === this.current?.line) i = n + this.current.hit + 1;
      n += line.hits.length;
    }
    // Screen readers should tell the answer to a key, but not every new match.
    this.counter.setAttribute("aria-live", this.asked ? "polite" : "off");
    this.counter.textContent = !n ? t("logs.noHits") : i ? t("logs.hits", { i, n }) : n;
    this.asked = false;
  }

  showAll() {
    for (const from of this.instances.values()) from.shown = true;
    this.press("onlyProblems", false);
    this.press("onlyHits", false);
    this.drawChips();
    this.filter();
  }

  // ---------------------------------------------------------- tools

  /** Lines the way "flotilla logs" prints them, without colours. */
  textOf(lines) {
    return lines.map((line) => (this.source.pod ? "" : `${line.from.name} | `) + line.text).join("\n");
  }

  /** Saves the whole log, or what is on the screen if there is no other. */
  async download() {
    let text;
    try {
      text = plainText(await get(this.source.file));
    } catch (e) {
      const lines = this.lines();
      if (!lines.length) return toast(e.message, "bad");
      text = this.textOf(lines) + "\n";
    }
    const url = URL.createObjectURL(new Blob([text], { type: "text/plain" }));
    h("a", { href: url, download: `${this.source.name}.log` }).click();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
  }

  /** Empties the view; only new lines are shown from now on. */
  clear(cleared = true) {
    this.cleared = cleared;
    this.near?.disconnect();
    this.near = new IntersectionObserver((changes) => {
      for (const { target, isIntersecting } of changes) target.classList.toggle("near", isIntersecting);
      this.update();
    }, { root: this.scroller, rootMargin: "300px" });
    this.list.replaceChildren();
    for (const from of this.instances.values()) from.rows = 0;
    this.queue = []; // new lines without an element
    this.past = []; // older ones, for the beginning of the list
    this.partial = "";
    this.problemCount = this.unseen = 0;
    this.current = null;
    this.older.hidden = true;
    this.follow(true);
    this.update();
  }

  /** Switches a toggle: a property of the same name and its button. */
  press(name, on) {
    this[name] = on;
    this[`${name}Button`].setAttribute("aria-pressed", String(on));
  }

  build() {
    const tool = (ico, label, onclick) => iconButton(ico, label, onclick, "ghost small icon-only");
    const toggle = (name, ico, label, changed) => {
      this[`${name}Button`] = tool(ico, label, () => { this.press(name, !this[name]); changed(); });
      this.press(name, Boolean(this[name]));
      return this[`${name}Button`];
    };
    const setWrap = () => {
      this.steady(() => this.classList.toggle("nowrap", !this.wrap));
      localStorage.setItem("flotilla.logs.wrap", this.wrap ? "on" : "off");
      this.update();
    };

    this.status = h("div", { role: "status" }, h("span", { class: "dot" }), h("span"));
    this.lastBeat = 0;
    this.field = h("input", {
      type: "search", class: "log-field", placeholder: t("logs.search"), "aria-label": t("logs.search"), autocomplete: "off", spellcheck: "false",
      oninput: (e) => this.search(e.target.value),
      onkeydown: (e) => {
        if (e.key === "Enter") this.go(e.shiftKey ? -1 : 1);
        else if (e.key === "Escape" && this.field.value) this.search("");
        else return;
        e.preventDefault();
        e.stopPropagation(); // Escape would also close the dialog
      },
    });
    this.counter = h("span", { class: "log-counter" });
    this.problems = toggle("onlyProblems", "alert", t("logs.onlyProblems"), () => this.filter());
    this.problems.classList.replace("icon-only", "log-problems");
    this.problems.append(h("span"));
    this.chips = h("div", { class: "log-chips", role: "group", "aria-label": t("logs.instances"), hidden: Boolean(this.source.pod) });
    this.older = h("div", { class: "log-older" }, h("span", null, t("logs.older")), " ",
      h("button", { type: "button", onclick: () => this.download() }, t("logs.downloadAll")));
    this.list = h("div");
    this.rest = h("div", { class: "log-line rest" }); // a line that is still being written
    this.scroller = h("div", {
      class: "log-lines", tabindex: "0", role: "log", "aria-live": "off", "aria-label": t("logs.title", { name: this.source.name }),
      onscroll: () => this.scrolled(),
      onpointerdown: (e) => this.select(e),
    }, h("div", { class: "log-sheet" }, this.older, this.list, this.rest));
    this.empty = h("div", { class: "log-empty" });
    this.jump = h("button", {
      class: "log-jump", type: "button",
      onclick: () => { this.follow(true); this.scroller.focus({ preventScroll: true }); },
    }, icon("chevronDown", 14), h("span"));

    this.append(
      h("div", { class: "log-tools" },
        this.status,
        h("div", { class: "log-search" },
          icon("search", 14), this.field, this.counter,
          h("div", { class: "log-search-tools" },
            tool("chevronUp", t("logs.previous"), () => this.go(-1)),
            tool("chevronDown", t("logs.next"), () => this.go(1)),
            toggle("onlyHits", "filter", t("logs.onlyHits"), () => this.filter()),
            tool("x", t("logs.clearSearch"), () => { this.search(""); this.field.focus(); }))),
        h("div", { class: "log-buttons" },
          this.problems,
          toggle("wrap", "wrap", t("logs.wrap"), setWrap),
          h("i"),
          tool("copy", t("logs.copy"), () => copyText(this.textOf(this.lines().filter((line) => !line.el.hidden)))),
          tool("download", t("logs.download"), () => this.download()),
          tool("clear", t("logs.clear"), () => this.clear()),
          tool("refresh", t("logs.reload"), () => this.reload()))),
      this.chips,
      h("div", { class: "log-box" }, this.scroller, this.empty, this.jump));

    this.classList.toggle("nowrap", !this.wrap);
    new ResizeObserver(() => this.update()).observe(this.scroller); // stay at the end
    this.addEventListener("keydown", (e) => this.shortcut(e));
  }

  /** Keys that work while the focus is in the log: Ctrl+F and / search in it
   *  (Ctrl+F in the search field opens the search of the browser as usual),
   *  End goes to the newest line, also if more are coming all the time. */
  shortcut(e) {
    if (e.target === this.field || e.altKey || e.shiftKey) return;
    const ctrl = e.ctrlKey || e.metaKey;
    // e.code is the key in this place of the keyboard: with a Ukrainian layout there are other letters on it
    if (ctrl ? e.key === "f" || e.code === "KeyF" : e.key === "/" || e.code === "Slash") {
      this.field.focus();
      this.field.select();
    } else if (e.key === "End" && e.target === this.scroller) {
      this.follow(true);
    } else {
      return;
    }
    e.preventDefault();
    e.stopPropagation(); // "/" also opens the search of the dashboard
  }

  /** Text must not run away while it is being selected with the mouse. */
  select(e) {
    if (e.pointerType !== "mouse" || e.target === this.scroller) return; // the scroller itself: its scrollbar
    this.selecting = true;
    window.addEventListener("pointerup", () => {
      this.selecting = false;
      if (!getSelection().isCollapsed) this.follow(false);
      this.update();
    }, { once: true });
  }

  // ---------------------------------------------------------- instances

  drawChips() {
    if (this.source.pod) return;
    const all = [...this.instances.values()];
    this.style.setProperty("--label", `${Math.min(24, Math.max(4, ...all.map((from) => from.label.length)))}ch`);
    patch(this.chips, all.map((from) => this.chip(from)), all.every((from) => from.shown) ? null
      : h("button", { class: "log-chip all", type: "button", onclick: () => this.showOnly(null) }, t("logs.all")));
  }

  chip(from) {
    const p = pod(from.name);
    const cls = [`pod-${from.color}`, from.shown ? "" : "off", from.running === false || isOver(p) ? "over" : "", from.trouble ? "trouble" : ""].join(" ");
    return h("button", {
      class: `log-chip ${cls}`, type: "button", "aria-pressed": String(from.shown), "data-key": from.name,
      title: from.trouble || t("logs.chip", { name: from.name, node: p?.spec.nodeName || "—" }),
      onclick: () => { from.shown = !from.shown; this.drawChips(); this.filter(); },
      ondblclick: () => this.showOnly(from),
    }, h("i"), h("span", null, from.label), from.trouble ? icon("alert", 12) : null);
  }

  /** Shows one instance, or all of them if it was the only one already. */
  showOnly(one) {
    const all = [...this.instances.values()];
    const alone = all.every((from) => from.shown === (from === one));
    for (const from of all) from.shown = !one || alone || from === one;
    this.drawChips();
    this.filter();
  }
}
globalThis.customElements?.define("log-view", LogView);

const samples = new WeakMap(); // style → an element that looks like it

/** A new element for text in this style. Cloning one is a lot faster than
 *  setting its colours each time, and a log has the same few all over. */
function styled(style) {
  let el = samples.get(style);
  if (!el) {
    const { cls = "", color = "", background = "" } = look(style) || {};
    el = h("span", { class: cls, style: { color, background } });
    samples.set(style, el);
  }
  return el.cloneNode();
}

// ------------------------------------------------------------ for the pages

/** A live log viewer for one instance. It stops by itself when it leaves the
 *  page; stop() is for callers that do not want to wait for that. */
export function logViewer(podName) {
  const el = new LogView(instanceLog(podName));
  return { el, stop: () => el.close() };
}

export function openLogs(podName) {
  const { el, stop } = logViewer(podName);
  modal({ title: t("logs.title", { name: podName }), body: el, wide: true, onClose: stop });
  el.scroller.focus({ preventScroll: true });
}

/**
 * logsTab("deployments", "shop") returns the function that renders the tab
 * with the logs of all instances, for tabs() in views/common.js. The stream
 * exists only while the tab is open.
 */
export function logsTab(resource, name) {
  let view;
  return () => (view?.isConnected ? view : view = new LogView(appLog(resource, name)));
}
