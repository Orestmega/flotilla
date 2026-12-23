// Tests of the log viewer's logic. No dependencies, node 24 or newer:
//
//   node --test "pkg/ui/jstest/*.test.mjs"
import assert from "node:assert/strict";
import { afterEach, describe, mock, test } from "node:test";
import {
  PLAIN, levelOf, levelTracker, lineMemory, lineSplitter, look, matcher, overlap, parseLine, pickColor, plainText,
  shortName, splitAtHits,
} from "../static/js/logs-core.js";
import { openLog } from "../static/js/logs-stream.js";

const ESC = "\u001b";
const text = (line) => line.map(([t]) => t).join("");

describe("lines", () => {
  test("pieces that are cut anywhere give the same lines", () => {
    const log = "one\n\ntwo with \u001b[32mcolour\u001b[0m\nїжак 🚀 end\nlast";
    for (let size = 1; size <= log.length; size++) {
      const split = lineSplitter(), lines = [];
      for (let i = 0; i < log.length; i += size) lines.push(...split.push(log.slice(i, i + size)));
      assert.deepEqual([...lines, split.rest], log.split("\n"), `pieces of ${size}`);
    }
  });

  test("a progress bar does not grow while it redraws its line", () => {
    const split = lineSplitter();
    assert.deepEqual(split.push(`${ESC}[33m`), []);
    for (let i = 0; i <= 100; i++) assert.deepEqual(split.push(`\rloading ${i}%`), []);
    assert.equal(split.rest, `${ESC}[33m\rloading 100%`, "the last state, in the colour set before it");
    assert.deepEqual(split.push("\r\n"), [`${ESC}[33m\rloading 100%\r`]);
    assert.equal(parseLine(`${ESC}[33m\rloading 100%\r`).text, "loading 100%");
  });

  test("a line without an end is cut", () => {
    const split = lineSplitter(10);
    assert.deepEqual(split.push("12345"), []);
    assert.deepEqual(split.push("678901"), ["12345678901"]);
    assert.deepEqual(split.push("2\n"), ["2"]);
  });

  test("overlap", () => {
    const cases = [
      ["a b c", "b c d", 2, "the log goes on"],
      ["a b c", "x y", 0, "nothing in common"],
      ["a b c", "b", null, "too early to tell"],
      ["a b c", "b c", 2, "nothing new"],
      ["a a a", "a a", null, "could still be the first ones"],
      ["a a a", "a a b", 2, "equal lines: rather one too few than twice"],
      ["", "a", 0, "nothing sent before"],
    ];
    const words = (s) => s.split(" ").filter(Boolean);
    for (const [sent, again, want, why] of cases) assert.equal(overlap(words(sent), words(again)), want, why);
  });

  test("no line is repeated after a lost connection", () => {
    const memory = lineMemory(3);
    const feed = (...lines) => lines.flatMap((l) => memory.fresh(l));
    assert.deepEqual(feed("1", "2", "3", "4"), ["1", "2", "3", "4"]);
    memory.reopened();
    assert.deepEqual(feed("2", "3", "4", "5", "6"), ["5", "6"]);
    memory.reopened(); // lines were missed in between
    assert.deepEqual(feed("9", "10"), ["9", "10"]);
    memory.reopened(); // the log is a new one that begins like the old one ends
    assert.deepEqual(feed("9"), []);
    assert.deepEqual(memory.release(), ["9"]);
    assert.deepEqual(feed("10"), ["10"]);
  });
});

describe("terminal codes", () => {
  test("text without codes stays as it is", () => {
    assert.deepEqual(parseLine("GET / 200\tok"), { text: "GET / 200\tok", parts: [["GET / 200\tok", PLAIN]], style: PLAIN });
    assert.deepEqual(parseLine("").parts, []);
  });

  test("colours and styles", () => {
    const { text: plain, parts, style } = parseLine(`${ESC}[2m10:00${ESC}[0m ${ESC}[1;31mERROR${ESC}[22m x${ESC}[m y`);
    assert.equal(plain, "10:00 ERROR x y");
    assert.deepEqual(parts, [["10:00", { dim: true }], [" ", {}], ["ERROR", { bold: true, fg: 1 }], [" x", { fg: 1 }], [" y", {}]]);
    assert.equal(style, PLAIN);
  });

  const styles = {
    "3;4;9": { italic: true, underline: true, strike: true },
    "4:3": { underline: true },
    "4;4:0": {},
    "94;101": { fg: 12, bg: 9 },
    "31;39;42;49": {},
    "38;5;3": { fg: 3 },
    "38;5;208;1": { fg: "#ff8700", bold: true },
    "48;5;240": { bg: "#585858" },
    "38;2;1;20;255": { fg: "#0114ff" },
    "38:2::1:20:255": { fg: "#0114ff" },
    "38:5:196": { fg: "#ff0000" },
    "58;5;1;32": { fg: 2 },
    "38;5": {},
    "38;5;999": {},
    "7;0;5": {},
  };
  for (const [codes, want] of Object.entries(styles)) {
    test(`ESC[${codes}m`, () => assert.deepEqual(parseLine(`${ESC}[${codes}mx`).parts, [["x", want]]));
  }

  test("a colour lasts until it is reset, also on the next line", () => {
    const first = parseLine(`${ESC}[31mone`);
    const second = parseLine("two", first.style);
    assert.deepEqual(second.parts, [["two", { fg: 1 }]]);
    assert.deepEqual(parseLine(`${ESC}[0mthree`, second.style).parts, [["three", {}]]);
  });

  test("a carriage return starts the line again", () => {
    assert.equal(parseLine("10%\r55%\r100%").text, "100%");
    assert.equal(parseLine("line from Windows\r").text, "line from Windows");
    assert.equal(parseLine(`${ESC}[2K${ESC}[1Gdone`).text, "done");
    assert.equal(parseLine(`wait${ESC}[2K${ESC}[Gdone`).text, "done");
    assert.deepEqual(parseLine(`${ESC}[32m10%\r20%`).parts, [["20%", { fg: 2 }]], "but not the colours");
  });

  test("other sequences disappear", () => {
    for (const code of [`${ESC}[2J`, `${ESC}[?25l`, `${ESC}[1;5H`, `${ESC}[10A`, `${ESC}]0;my title\u0007`, `${ESC}]8;;https://x.y${ESC}\\`,
      `${ESC}P1$r0m${ESC}\\`, `${ESC}(B`, `${ESC}=`, `${ESC}7`, "\u0007", "\u0008", "\u0000", "\u009f"]) {
      assert.equal(parseLine(`a${code}b`).text, "ab", JSON.stringify(code));
    }
    assert.equal(parseLine(`cut off ${ESC}[3`).text, "cut off ");
    assert.equal(parseLine(`cut off ${ESC}`).text, "cut off ");
    assert.equal(parseLine(`title ${ESC}]0;without an end`).text, "title 0;without an end");
  });

  test("a log as plain text", () => {
    assert.equal(plainText(`${ESC}[32mok${ESC}[0m\r\n10%\r20%\n`), "ok\n20%\n");
  });

  test("how a style looks on the page", () => {
    assert.equal(look(PLAIN), null);
    assert.deepEqual(look({ bold: true, dim: true }), { cls: "t-bold t-dim" });
    assert.deepEqual(look({ bold: true, fg: 1 }), { cls: "t-bold", color: "var(--c1)" }, "a colour of the theme");
    assert.match(look({ fg: "#ff8700" }).color, /^oklch\(from #ff8700 clamp\(/, "adapted to the theme");
    assert.deepEqual(look({ fg: 0, bg: 2 }), { cls: "", background: "var(--b2)", color: "var(--b0)" }, "really black on green");
    assert.deepEqual(look({ bg: 3 }), { cls: "", background: "var(--b3)", color: "#000" });
    assert.deepEqual(look({ bg: "#101010" }), { cls: "", background: "#101010", color: "#fff" });
    assert.deepEqual(look({ inverse: true }), { cls: "", background: "var(--log-text)", color: "var(--log-bg)" });
    assert.deepEqual(look({ inverse: true, fg: 2 }), { cls: "", background: "var(--b2)", color: "#000" });
    assert.deepEqual(look({ inverse: true, fg: 2, bg: 0 }), { cls: "", background: "var(--b2)", color: "var(--b0)" });
  });
});

describe("levels", () => {
  const cases = {
    error: [
      "10:11:12.123 ERROR payment failed",
      "2026-12-24 10:11:12,123 - app - ERROR - boom",
      "ERROR:root:boom",
      "[2026-12-24 10:11:12] production.ERROR: boom",
      "2026/12/24 10:11:12 [error] 12#0: *1 open() failed",
      "[pid 12] [core:error] AH00037",
      'time=2026-12-24T10:11:12Z level=ERROR msg="boom"',
      "ts=1 level=error msg=boom",
      "E1224 10:11:12.123456    1 main.go:5] boom",
      "E, [2026-12-24T10:11:12.1 #1] ERROR -- : boom",
      "fail: Microsoft.AspNetCore.Server[13]",
      "error: could not compile `app`",
      "error[E0382]: borrow of moved value",
      "src/app.ts(3,5): error TS2304: Cannot find name 'x'.",
      "TypeError: x is not a function",
      "Error: ETIMEDOUT",
      "AxiosError [ERR_BAD_REQUEST]: 400",
      "java.lang.IllegalStateException: boom",
      "django.db.utils.OperationalError: no such table",
      'Exception in thread "main" java.lang.Error',
      "Traceback (most recent call last):",
      "Unhandled exception. System.Exception: boom",
      "Uncaught Error: boom",
      "panic: runtime error: index out of range [5]",
      "thread 'main' panicked at src/main.rs:2:5:",
      "npm ERR! code ELIFECYCLE",
      "npm error code E404",
      "PHP Fatal error:  Uncaught boom",
      "1:M 24 Dec 2026 FATAL: password authentication failed",
      '{"level":"error","msg":"boom"}',
      '{"severity":"CRITICAL","message":"boom"}',
      '{"level":50,"msg":"boom"}',
      '{"@l":"Fatal","@m":"boom"}',
      '{"log":{"level":"error"},"message":"boom"}',
      "[flotilla] failed to start process: file not found",
      "[flotilla] 2026-12-24T10:11:12Z process exited with code 1",
      "[flotilla] liveness probe failed (timeout), killing process",
    ],
    warn: [
      "10:11:12.123 WARN  slow query",
      "WARNING: This is a development server.",
      "[warn] deprecated",
      "level=warning msg=slow",
      "warn: Microsoft.Hosting[0]",
      "npm warn deprecated glob@7",
      "warning package.json: No license field",
      "W1224 10:11:12.123456    1 main.go:5] careful",
      '{"level":"warn","msg":"slow"}',
      '{"level":40,"msg":"slow"}',
    ],
    other: [
      "10:11:12.123 INFO  retry after error: timeout",
      "INFO ERROR is only a word here",
      "level=info msg=\"error: nothing\"",
      "info: Microsoft.Hosting.Lifetime[14]",
      "2026-12-24 LOG: database system is ready",
      '{"level":"info","error":"none","msg":"ERROR"}',
      '{"level":30}',
      "[flotilla] 2026-12-24T10:11:12Z process exited with code 0",
      "[flotilla] 2026-12-24T10:11:12Z starting: node error.js",
    ],
    "": [
      "",
      "listening on http://127.0.0.1:3000",
      "GET /errors 200",
      "GET /ERROR 200",
      "0 errors, 0 warnings",
      "Errors: 0",
      "LOG_LEVEL=ERROR_ONLY",
      "ErrorBoundary: rendered",
      "no-warn-mode",
      '{"msg":"no level"}',
      "{ broken json",
      "x".repeat(300) + " ERROR",
    ],
  };
  for (const [want, lines] of Object.entries(cases)) {
    for (const line of lines) test(`${want || "none"}: ${line.slice(0, 60)}`, () => assert.equal(levelOf(line), want));
  }

  // One letter per line: E and W start a problem, e and w continue it.
  const levels = (log) => {
    const next = levelTracker();
    return log.split("\n").map((l) => {
      const { level, starts } = next(l);
      const letter = level ? level[0] : "-";
      return starts ? letter.toUpperCase() : letter;
    }).join("");
  };

  test("stack traces belong to the error above them", () => {
    assert.equal(levels([
      "10:00 INFO start",
      "10:01 ERROR payment timed out",
      "Error: ETIMEDOUT",
      "    at Socket.<anonymous> (/srv/pay.js:88:13)",
      "    at Socket.emit (node:events:518:28) {",
      "  code: 'ETIMEDOUT'",
      "}",
      "listening again",
      "  indented, but not after an error",
    ].join("\n")), "-Eeeeee--");
    assert.equal(levels([
      "java.lang.RuntimeException: boom",
      "\tat com.shop.Pay.run(Pay.java:10)",
      "Caused by: java.io.IOException: broken pipe",
      "\t... 3 more",
      "10:02 WARN slow",
      "\tdetails",
      "10:03 ERROR next",
    ].join("\n")), "EeeeWwE");
    assert.equal(levels([
      "Traceback (most recent call last):",
      '  File "app.py", line 3, in <module>',
      "    raise ValueError(1)",
      "ValueError: 1",
      "",
      "During handling of the above exception, another exception occurred:",
      "done",
    ].join("\n")), "Eeee---");
  });

  test("traces of Go have empty lines and are not indented", () => {
    assert.equal(levels([
      "panic: runtime error: invalid memory address or nil pointer dereference",
      "[signal SIGSEGV: segmentation violation code=0x2 addr=0x0 pc=0x1]",
      "",
      "goroutine 1 [running]:",
      "main.(*Shop).pay(0xc000012345, {0x10, 0x20})",
      "\t/srv/shop/main.go:12 +0x1d",
      "main.main()",
      "\t/srv/shop/main.go:5 +0x1d",
      "exit status 2",
      "[flotilla] 2026-12-24T10:11:12Z process exited with code 2",
      "",
    ].join("\n")), "EeeeeeeeeE-");
  });
});

describe("search", () => {
  test("ignores case and takes every character literally", () => {
    assert.deepEqual(matcher("error")("Error, ERROR"), [[0, 5], [7, 12]]);
    assert.deepEqual(matcher("ЇЖАК")("два їжаки"), [[4, 8]]);
    assert.deepEqual(matcher("a.b(c)*[d]\\")("a.b(c)*[d]\\ axb"), [[0, 11]]);
    assert.deepEqual(matcher("aa")("aaaa"), [[0, 2], [2, 4]]);
    assert.equal(matcher("x")("abc"), null);
    assert.equal(matcher(""), null);
    assert.equal(matcher("  "), null);
  });

  test("hits are cut out of the coloured parts", () => {
    const { parts, text: plain } = parseLine(`GET /${ESC}[32mcart${ESC}[0m 200 cart`);
    const hits = matcher("t /cart")(plain);
    assert.deepEqual(splitAtHits(parts, hits), [
      ["GE", {}, -1], ["T /", {}, 0], ["cart", { fg: 2 }, 0], [" 200 cart", {}, -1],
    ]);
    for (const query of ["c", "a", "t", "cart", "0", "GET /cart 200 cart"]) {
      const cut = splitAtHits(parts, matcher(query)(plain));
      assert.equal(text(cut), plain, `"${query}" loses nothing`);
      const found = cut.filter((c) => c[2] >= 0).map((c) => c[0]).join("");
      assert.equal(found.toLowerCase(), query.toLowerCase().repeat(plain.toLowerCase().split(query.toLowerCase()).length - 1));
    }
    assert.deepEqual(splitAtHits(parts, null).map((c) => c[2]), [-1, -1, -1]);
  });
});

describe("instances", () => {
  test("short names", () => {
    assert.equal(shortName("shop-web-1cpllj0-x4vxf"), "x4vxf");
    assert.equal(shortName("web"), "web");
    assert.equal(shortName("web-"), "web-");
  });

  test("a colour follows from the name, but two instances do not share one", () => {
    const taken = new Set();
    const first = pickColor("web-x4vxf", taken, 8);
    assert.equal(pickColor("web-x4vxf", taken, 8), first);
    for (let i = 0; i < 8; i++) taken.add(pickColor(`web-${i}`, taken, 8));
    assert.deepEqual([...taken].sort(), [0, 1, 2, 3, 4, 5, 6, 7]);
    assert.ok(pickColor("web-more", taken, 8) < 8);
  });
});

describe("the stream", () => {
  afterEach(() => mock.reset());

  /** Answers every request with the next script: a status, or a function that
   *  gets { send, end, fail } to write the body. */
  function serve(...scripts) {
    const requests = [];
    mock.method(globalThis, "fetch", async (url, { signal }) => {
      requests.push(url);
      const script = scripts[Math.min(requests.length, scripts.length) - 1];
      if (script === "down") throw new TypeError("fetch failed");
      if (typeof script !== "function") return script;
      const body = new ReadableStream({
        start(c) {
          signal.addEventListener("abort", () => c.error(signal.reason));
          const bytes = (s) => (typeof s === "string" ? new TextEncoder().encode(s) : s);
          script({
            send: (s) => { if (!signal.aborted) c.enqueue(bytes(s)); },
            end: () => c.close(),
            fail: () => c.error(new TypeError("network error")),
          });
        },
      });
      return new Response(body);
    });
    return requests;
  }

  /** Opens a log and collects what it reports; until(state) waits for a state. */
  function open(source) {
    const seen = { lines: [], states: [], partial: [] };
    let wake = () => {};
    const log = openLog({ url: (follow) => `/log?follow=${follow}`, ...source }, {
      entries: (list) => { seen.lines.push(...list.map((e) => (e.event ? `${e.pod} ${e.event}` : `${e.pod}: ${e.line}`))); wake(); },
      partial: (p) => seen.partial.push(p),
      state: (s, why) => { seen.states.push(why ? `${s} (${why})` : s); wake(); },
    }, 5);
    seen.until = async (cond) => {
      while (!cond()) await new Promise((r) => { wake = r; });
    };
    return Object.assign(seen, { log });
  }

  const json = (status, body) => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });

  test("letters of several bytes survive any cut", async () => {
    const bytes = new TextEncoder().encode("їжак 🚀\nостанній");
    serve(({ send, end }) => { for (const b of bytes) send(new Uint8Array([b])); end(); });
    const l = open({ pod: "a", over: () => true });
    await l.until(() => l.states.includes("ended"));
    assert.deepEqual(l.lines, ["a: їжак 🚀", "a: останній"], "the last line counts although it has no line break");
    assert.deepEqual(l.states, ["live", "ended"]);
  });

  test("a line that is still being written is shown", async () => {
    serve(({ send }) => send("hello\nPassword: "));
    const l = open({ pod: "a" });
    await l.until(() => l.lines.length === 1);
    assert.deepEqual(l.partial, ["Password: "]);
    l.log.close();
  });

  test("comes back after a lost connection and repeats nothing", async () => {
    const requests = serve(
      ({ send, fail }) => { send("1\n2\nhalf a li"); setTimeout(fail, 20); },
      "down",
      ({ send }) => send("1\n2\nhalf a line\n"),
    );
    const l = open({ pod: "a" });
    await l.until(() => l.lines.length === 3);
    assert.deepEqual(l.lines, ["a: 1", "a: 2", "a: half a line"]);
    assert.deepEqual(l.states, ["live", "lost", "lost", "live"]);
    assert.equal(requests.length, 3);
    l.log.close();
  });

  test("a followed log that just stops was cut off", async () => {
    serve(({ send, end }) => { send("1\n"); end(); }, ({ send }) => send("1\n2\n"));
    const l = open({ pod: "a" });
    await l.until(() => l.lines.length === 2);
    assert.deepEqual(l.states, ["live", "lost", "live"]);
    l.log.close();
  });

  test("reads to the end once the instance is over", async () => {
    let over = false;
    const requests = serve(({ send }) => send("1\n"), ({ send, end }) => { send("1\nbye\n"); end(); });
    const l = open({ pod: "a", over: () => over });
    await l.until(() => l.lines.length === 1);
    over = true;
    l.log.reopen();
    await l.until(() => l.states.at(-1) === "ended");
    assert.deepEqual(l.lines, ["a: 1", "a: bye"]);
    assert.deepEqual(requests, ["/log?follow=true", "/log?follow=false"]);
  });

  test("the merged log of an app", async () => {
    const entry = (o) => JSON.stringify(o) + "\n";
    serve(
      ({ send, end }) => {
        send(entry({ pod: "a", event: "start" }) + entry({ pod: "b", event: "start" }) + entry({ pod: "a", line: "1" }).slice(0, 9));
        send(entry({ pod: "a", line: "1" }).slice(9) + entry({ event: "ping" }) + entry({ pod: "b", line: "" }));
        end();
      },
      ({ send, end }) => {
        send(entry({ pod: "b", line: "" }) + entry({ pod: "a", line: "1" }) + entry({ pod: "a", line: "2" }) + entry({ pod: "a", event: "end" }));
        send(entry({ event: "end" }));
        end();
      },
    );
    const l = open({});
    await l.until(() => l.states.at(-1) === "ended");
    assert.deepEqual(l.lines, ["a start", "b start", "a: 1", "b: ", "a: 2", "a end"]);
    assert.deepEqual(l.states, ["live", "lost", "live", "ended"], "only the end entry means that it is complete");
    assert.deepEqual(l.partial, [""]);
  });

  test("refused requests", async () => {
    const cases = [
      [json(403, { reason: "Forbidden", message: "no" }), "denied"],
      [json(404, { reason: "NotFound", message: "pod not found" }), "gone"],
      [new Response("no logs for pod a", { status: 404 }), "waiting"],
      [json(400, { reason: "BadRequest", message: "not scheduled yet" }), "waiting"],
      [json(503, { reason: "Unavailable", message: "node n2 is not reachable" }), "lost (node n2 is not reachable)"],
      ["down", "lost"],
    ];
    for (const [answer, want] of cases) {
      serve(answer);
      const l = open({ pod: "a" });
      await l.until(() => l.states.length > 0);
      assert.deepEqual(l.states, [want]);
      l.log.close();
      mock.reset();
    }
    serve(new Response("no logs for pod a", { status: 404 }));
    const l = open({ pod: "a", over: () => true });
    await l.until(() => l.states.length > 0);
    assert.deepEqual(l.states, ["ended"], "it failed before it could write anything");
  });

  test("nothing is reported after close()", async () => {
    serve(({ send }) => { send("1\n"); setTimeout(() => send("2\n"), 20); });
    const l = open({ pod: "a" });
    await l.until(() => l.lines.length === 1);
    l.log.close();
    await new Promise((r) => setTimeout(r, 60));
    assert.deepEqual([l.lines, l.states], [["a: 1"], ["live"]]);
  });
});
