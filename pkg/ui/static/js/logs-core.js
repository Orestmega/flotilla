// What the log viewer knows about logs: lines, terminal colours, levels,
// search. No DOM and no translations in here, so node can test it
// (pkg/ui/jstest/logs.test.mjs). logs-stream.js fetches the logs, logs.js
// shows them.

// ------------------------------------------------------------ lines

/**
 * lineSplitter() turns pieces of text that were cut anywhere into whole lines.
 * push(piece) returns the lines that are complete now; rest is the beginning
 * of the next one. (Letters of several bytes are TextDecoder's business.)
 * A line that never ends is cut at `limit` characters.
 */
export function lineSplitter(limit = 256 * 1024) {
  let rest = "";
  return {
    get rest() { return rest; },
    push(piece) {
      const lines = (rest + piece).split("\n");
      rest = lines.pop();
      // A progress bar redraws its line for minutes without ending it. Only
      // the last state counts, and the colours that were switched on before.
      const redraw = rest.lastIndexOf("\r", rest.length - 2);
      if (redraw > 0) rest = (rest.slice(0, redraw).match(COLOR_CODES) || []).join("") + rest.slice(redraw);
      if (rest.length > limit) {
        lines.push(rest);
        rest = "";
      }
      return lines;
    },
  };
}

/** Compare the end of `sent` with the beginning of `again`: how many lines do
 *  they share? null while `again` is too short to tell. The longest match
 *  wins: it is better to lose one of several equal lines than to repeat many. */
export function overlap(sent, again) {
  for (let i = 0; i < sent.length; i++) {
    const n = Math.min(sent.length - i, again.length);
    let k = 0;
    while (k < n && sent[i + k] === again[k]) k++;
    if (k === n) return n === sent.length - i ? n : null;
  }
  return 0;
}

/**
 * lineMemory(limit) remembers the last lines of one instance. After a lost
 * connection the log starts with old lines again: call reopened(), and
 * fresh(line) returns only what has not been seen yet. While that is not clear
 * it holds the lines back; release() returns them when no more are coming.
 */
export function lineMemory(limit = 1000) {
  let recent = [];
  let held = null; // lines after reopening that look like old ones so far
  const remember = (lines) => {
    recent.push(...lines);
    if (recent.length > 2 * limit) recent = recent.slice(-limit);
    return lines;
  };
  return {
    reopened() { held = recent.length ? [] : null; },
    fresh(line) {
      if (!held) return remember([line]);
      held.push(line);
      const known = overlap(recent, held);
      if (known === null) return [];
      const lines = held.slice(known);
      held = null;
      return remember(lines);
    },
    release() {
      const lines = held || [];
      held = null;
      return remember(lines);
    },
  };
}

// ------------------------------------------------------------ terminal codes

const COLOR_CODES = /\u001b\[[0-9:;]*m/g;
// Everything that is not text: ESC [ … (colours, cursor), ESC ] … (window
// title, links), ESC P … (device strings), other ESC sequences, single
// control characters. Tabs stay. Titles and strings without an end lose only
// their first two characters: rather some garbage than a missing line.
const CONTROL = /\u001b(?:\[([0-9:;<=>?]*)[ -/]*([@-~])?|\](?:[^\u0007\u001b]*(?:\u0007|\u001b\\))?|[PX^_](?:[^\u001b]*\u001b\\)?|[ -/]*[0-~])?|[\u0000-\u0008\u000a-\u001f\u007f-\u009f]/g;
const HAS_CONTROL = /[\u0000-\u0008\u000a-\u001f\u007f-\u009f]/;

/** No colours at all. Styles are never changed in place, so lines share them. */
export const PLAIN = Object.freeze({});

/**
 * parseLine(raw, style) → { text, parts: [[text, style], …], style }
 * Interprets the escape codes of one line. Colours that are still on at its
 * end are returned as style and have to be passed on to the next line.
 */
export function parseLine(raw, style = PLAIN) {
  if (!HAS_CONTROL.test(raw)) return { text: raw, parts: raw ? [[raw, style]] : [], style };
  let parts = [], from = 0, redraw = false;
  const take = (to) => {
    if (to <= from) return;
    // The cursor went back to the start: this text covers what was there.
    if (redraw) { parts = []; redraw = false; }
    parts.push([raw.slice(from, to), style]);
  };
  for (const m of raw.matchAll(CONTROL)) {
    take(m.index);
    from = m.index + m[0].length;
    if (m[2] === "m") style = applyColors(m[1], style);
    else if (m[0] === "\r" || (m[2] === "G" && Number(m[1] || 1) <= 1)) redraw = true;
  }
  take(raw.length);
  return { text: parts.map((p) => p[0]).join(""), parts, style };
}

/** The text of a log without escape codes, e.g. for a file. */
export const plainText = (log) => log.split("\n").map((l) => parseLine(l).text).join("\n");

const FLAGS = { 1: "bold", 2: "dim", 3: "italic", 4: "underline", 7: "inverse", 9: "strike" };
const FLAGS_OFF = { 22: ["bold", "dim"], 23: ["italic"], 24: ["underline"], 27: ["inverse"], 29: ["strike"] };

const changes = new WeakMap(); // style → params → the style after them

/**
 * applyColors("1;31", style) → the style after ESC[1;31m. Colours are numbers
 * 0–15 (the theme decides how they look) or "#rrggbb". The same change always
 * gives the same object: that is faster, and the viewer can keep things per style.
 */
export function applyColors(params, style) {
  let known = changes.get(style);
  if (!known || known.size > 500) changes.set(style, known = new Map()); // more than any program needs
  let next = known.get(params);
  if (!next) known.set(params, next = change(params, style));
  return next;
}

function change(params, style) {
  const s = { ...style };
  const codes = params.split(";");
  for (let i = 0; i < codes.length; i++) {
    const sub = codes[i].split(":").map(Number); // 38:2::255:0:0 is one code with colons
    const n = sub[0];
    if (n === 0) for (const k of Object.keys(s)) delete s[k];
    else if (n === 4 && sub[1] === 0) delete s.underline;
    else if (FLAGS[n]) s[FLAGS[n]] = true;
    else if (FLAGS_OFF[n]) for (const k of FLAGS_OFF[n]) delete s[k];
    else if (n >= 30 && n <= 37) s.fg = n - 30;
    else if (n >= 90 && n <= 97) s.fg = n - 82;
    else if (n >= 40 && n <= 47) s.bg = n - 40;
    else if (n >= 100 && n <= 107) s.bg = n - 92;
    else if (n === 39) delete s.fg;
    else if (n === 49) delete s.bg;
    else if (n === 38 || n === 48 || n === 58) { // 58: colour of the underline, only to be skipped
      let color;
      if (sub.length > 1) color = sub[1] === 5 ? indexed(sub[2]) : rgb(sub.slice(-3));
      else if (codes[i + 1] === "5") { color = indexed(Number(codes[i + 2])); i += 2; }
      else if (codes[i + 1] === "2") { color = rgb(codes.slice(i + 2, i + 5).map(Number)); i += 4; }
      if (color !== undefined && n !== 58) s[n === 38 ? "fg" : "bg"] = color;
    }
  }
  return Object.keys(s).length ? s : PLAIN;
}

const rgb = (c) => "#" + [0, 1, 2].map((i) => Math.min(255, Math.max(0, c[i] | 0)).toString(16).padStart(2, "0")).join("");

// The 256 colours: 16 named ones, a 6×6×6 cube and 24 shades of grey.
function indexed(n) {
  if (!(n >= 0 && n <= 255)) return undefined;
  if (n < 16) return n;
  if (n >= 232) return rgb([8, 8, 8].map((v) => v + 10 * (n - 232)));
  const level = (v) => (v ? 55 + 40 * v : 0);
  n -= 16;
  return rgb([level(Math.floor(n / 36)), level(Math.floor(n / 6) % 6), level(n % 6)]);
}

/**
 * look(style) → { cls, color, background } for an element, null for plain text.
 *
 * Programs choose their colours for a black terminal. In a light theme half of
 * them would be hard to read, so text on the background of the log uses the
 * variables --c0 … --c15 of the theme, and other colours are made darker or
 * lighter until they fit. Text on a coloured background is another matter:
 * there both colours are taken as they are (--b0 … --b15).
 */
export function look(style) {
  if (style === PLAIN) return null;
  let { fg, bg } = style;
  if (style.inverse) [fg, bg] = [bg, fg ?? "text"];
  const cls = ["bold", "dim", "italic", "underline", "strike"].filter((k) => style[k]).map((k) => "t-" + k).join(" ");
  if (bg === "text") return { cls, background: "var(--log-text)", color: fg === undefined ? "var(--log-bg)" : solid(fg) };
  if (bg !== undefined) return { cls, background: solid(bg), color: fg !== undefined ? solid(fg) : isDark(bg) ? "#fff" : "#000" };
  if (fg === undefined) return { cls };
  return { cls, color: typeof fg === "number" ? `var(--c${fg})` : `oklch(from ${fg} clamp(var(--l-min), l, var(--l-max)) c h)` };
}

const solid = (color) => (typeof color === "number" ? `var(--b${color})` : color);

function isDark(color) {
  if (typeof color === "number") return [0, 1, 4, 5, 8].includes(color); // see --b0 … --b15 in style.css
  const [r, g, b] = [1, 3, 5].map((i) => parseInt(color.slice(i, i + 2), 16));
  return 0.299 * r + 0.587 * g + 0.114 * b < 140;
}

// ------------------------------------------------------------ levels

// Names of levels in capitals, as most loggers print them …
const LEVEL_CAPS = /(?:^|[^\w/-])(TRACE|DEBUG|DBG|VERBOSE|INFO|INF|NOTICE|LOG|WARN(?:ING)?|WRN|ERR(?:OR)?|FATAL|FTL|CRIT(?:ICAL)?|PANIC|SEVERE|ALERT|EMERG(?:ENCY)?)(?![\w/-])/;
// … and in any case where the punctuation leaves no doubt: [error], <warn>,
// level=error, "error: …", "error[E0382]: …", "error TS2304: …"
const LEVEL_MARKED = /[[<(](?:[\w.]+:)?(trace|debug|info|notice|warn(?:ing)?|err(?:or)?|crit(?:ical)?|fatal|alert|emerg)[\])>]|\b(?:level|lvl|severity)=["']?(\w+)|(?:^|\s)(trace|debug|info|warn(?:ing)?|error|fatal|fail|crit)(?:\[\w+\]| [A-Z]+\d+)?:(?=\s|$)/i;
// Lines that say it at their beginning without naming a level.
const TROUBLE = /^(?:(?:[\w$]+[./])*(?:[A-Z]\w*)?(?:Error|Exception)(?::|$|\s[[(])|Uncaught |Unhandled |Traceback \(|Caused by: |Exception in thread|panic: |fatal error: |goroutine \d+ \[|thread '.*' panicked|Segmentation fault|PHP (?:Fatal|Parse) error|npm (?:ERR!|error)|error )/;
const WARNING = /^(?:PHP Warning|npm warn|npm WARN|warning )/;
const LETTER = /^(?:([EFWID])\d{4} \d\d:\d\d:\d\d|([EFWID]), \[)/; // klog, Ruby
const SEARCHED = 160; // the level is at the beginning, everything after it is the message

const rank = (word) => (/^(?:err|fatal|ftl|crit|panic|severe|alert|emerg|fail|[ef]$)/i.test(word) ? "error" : /^(?:warn|wrn|w$)/i.test(word) ? "warn" : "other");

/** levelOf(text) → "error", "warn", "other" (e.g. info), or "" if the line does not say. */
export function levelOf(text) {
  if (text[0] === "{") {
    const level = jsonLevel(text);
    if (level) return level;
  }
  if (text.startsWith("[flotilla] ")) { // written by the agent, see pkg/agent/worker.go
    return /process exited with code (?!0$)|failed to start|cannot prepare|killing process/.test(text) ? "error" : "other";
  }
  const start = text.slice(0, SEARCHED);
  const letter = LETTER.exec(start);
  if (letter) return rank(letter[1] || letter[2]);
  // Whichever comes first is the level: "INFO retry after error: timeout".
  const caps = LEVEL_CAPS.exec(start), marked = LEVEL_MARKED.exec(start);
  if (caps && (!marked || caps.index <= marked.index)) return rank(caps[1]);
  if (marked) return rank(marked[1] || marked[2] || marked[3]);
  if (TROUBLE.test(start)) return "error";
  return WARNING.test(start) ? "warn" : "";
}

function jsonLevel(text) {
  let o;
  try { o = JSON.parse(text); } catch { return ""; }
  const level = o.level ?? o.lvl ?? o.severity ?? o.levelname ?? o.loglevel ?? o["log.level"] ?? o["@l"] ?? o.log?.level;
  if (typeof level === "number") return level >= 50 ? "error" : level >= 40 ? "warn" : "other"; // pino, bunyan
  return typeof level === "string" ? rank(level) : "";
}

// Lines without a level that belong to the problem above them: stack traces,
// printed objects, the source line of a Python traceback.
const CONTINUES = /^(?:\s+\S|[)\]}]+[,;]?$|During handling of |The above exception )/;
// A Go panic also has empty lines and lines that are not indented.
const GO_TRACE = /^(?:$|\s|\[signal |created by |exit status \d+$|[\w./*()\-[\]{}]+\()/;

/**
 * levelTracker() returns a function that is called with every line of one
 * instance. It answers { level, starts }: level is "error", "warn" or "", also
 * for lines that continue a problem; starts is true for the first line of one.
 */
export function levelTracker() {
  let level = "", go = false;
  return (text) => {
    const before = level, own = levelOf(text), start = text.slice(0, SEARCHED);
    if (own) {
      level = own === "other" ? "" : own;
      go = /^(?:panic|fatal error): /.test(start) || (go && TROUBLE.test(start)); // "goroutine 7 [running]:"
    } else if (!(go ? GO_TRACE : CONTINUES).test(start)) {
      level = "";
      go = false;
    }
    // An exception right after an error explains it and is not one more.
    return { level, starts: level !== "" && own !== "" && !(before === "error" && TROUBLE.test(start)) };
  };
}

// ------------------------------------------------------------ search

/** matcher("shop") → text => [[from, to], …], or null if there is no match.
 *  Without a query there is no matcher (null). Case does not matter. */
export function matcher(query) {
  if (!query.trim()) return null;
  const re = new RegExp(query.replace(/[\\^$.*+?()[\]{}|]/g, "\\$&"), "giu");
  return (text) => {
    const hits = [];
    for (const m of text.matchAll(re)) hits.push([m.index, m.index + m[0].length]);
    return hits.length ? hits : null;
  };
}

/** Cut the parts of a line at the hits: [[text, style, hit], …] where hit is
 *  the index of the hit or -1. */
export function splitAtHits(parts, hits) {
  if (!hits) return parts.map(([text, style]) => [text, style, -1]);
  const out = [];
  let start = 0, i = 0;
  for (const [text, style] of parts) {
    const end = start + text.length;
    for (let pos = start; pos < end;) {
      while (i < hits.length && hits[i][1] <= pos) i++;
      const [from, to] = hits[i] || [Infinity, Infinity];
      const inside = from <= pos;
      const next = Math.min(end, inside ? to : from);
      out.push([text.slice(pos - start, next - start), style, inside ? i : -1]);
      pos = next;
    }
    start = end;
  }
  return out;
}

// ------------------------------------------------------------ instances

/** The part of an instance's name that differs: "x4vxf" of "web-1cpllj0-x4vxf". */
export const shortName = (pod) => pod.slice(pod.lastIndexOf("-") + 1) || pod;

/**
 * pickColor(name, taken, count) → one of count colours. It follows from the
 * name, so an instance keeps its colour after a reload; only if another
 * instance has it already, the next free one is used.
 */
export function pickColor(name, taken, count) {
  let hash = 2166136261;
  for (let i = 0; i < name.length; i++) hash = Math.imul(hash ^ name.charCodeAt(i), 16777619) >>> 0;
  const first = hash % count;
  for (let i = 0; i < count; i++) {
    const c = (first + i) % count;
    if (!taken.has(c)) return c;
  }
  return first;
}
