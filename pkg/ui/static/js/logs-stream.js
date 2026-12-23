// Keeps the log of one instance or of a whole app open: reads the stream,
// opens it again when the connection is lost, and leaves out the lines that
// were there before. No DOM in here, so node can test it
// (pkg/ui/jstest/logs.test.mjs).
import { lineMemory, lineSplitter } from "./logs-core.js";

const QUIET = 1000; // ms without data after which the server has sent all it had
const BUSY = 12; // ms of work after which the page gets a chance to paint

/**
 * openLog(source, on) opens a log and returns { reopen(), close() }.
 *
 *   source.url(follow)   the address of the log
 *   source.pod           the instance whose plain log this is; without it the
 *                        log is a merged one with an api.LogEntry per line
 *   source.over()        true when a plain log will not grow any more (a
 *                        merged one says so itself)
 *
 *   on.entries(entries)  new lines { pod, line } and events { pod, event, message }
 *   on.partial(text)     the beginning of a line that is still being written
 *   on.state(state, why) what is going on now:
 *     "live"     connected
 *     "waiting"  the instance has not started yet  } both go on trying
 *     "lost"     server or computer not reachable  }
 *     "ended"    the log is complete
 *     "gone"     the instance or app does not exist (any more)
 *     "denied"   the user may not read logs
 *
 * reopen() starts over at once, e.g. because something has changed. Lines that
 * were delivered before are not delivered again. retry is the first pause (ms)
 * after a lost connection; it doubles as long as nobody answers.
 */
export function openLog(source, on, retry = 1000) {
  const memories = new Map(); // instance → its last lines
  let abort = null, timer = 0, attempt = 0;

  async function connect() {
    close();
    const { signal } = abort = new AbortController();
    const follow = !source.over?.();
    const res = await fetch(source.url(follow), { signal }).catch(() => null);
    if (signal.aborted) return;
    const [state, why] = !res ? ["lost"] : res.ok ? await read(res.body, follow, signal) : await refusal(res, follow);
    if (signal.aborted) return;
    on.state(state, why);
    if (state === "waiting") timer = setTimeout(connect, retry);
    if (state === "lost") timer = setTimeout(connect, Math.min(retry * 2 ** attempt++, 10_000));
  }

  function close() {
    clearTimeout(timer);
    abort?.abort();
  }

  async function read(body, follow, signal) {
    attempt = 0;
    on.state("live");
    for (const memory of memories.values()) memory.reopened();
    const reader = body.getReader(), decoder = new TextDecoder();
    const splitter = lineSplitter(source.pod ? undefined : Infinity); // half a JSON object is of no use
    let entries = [], complete = false, quiet = 0, busy = 0;

    const add = (pod, line) => {
      if (!memories.has(pod)) memories.set(pod, lineMemory());
      for (const fresh of memories.get(pod).fresh(line)) entries.push({ pod, line: fresh });
    };
    const deliver = () => {
      if (entries.length) on.entries(entries);
      entries = [];
    };
    const release = () => {
      for (const [pod, memory] of memories) for (const line of memory.release()) entries.push({ pod, line });
      deliver();
    };

    for (;;) {
      const chunk = await reader.read().catch(() => null); // null: the connection broke
      clearTimeout(quiet);
      if (signal.aborted) return [];
      if (!chunk || chunk.done) {
        if (!chunk || !(complete || (source.pod && !follow))) return ["lost"];
        if (splitter.rest) add(source.pod, splitter.rest); // the last line had no line break
        on.partial("");
        release();
        return ["ended"];
      }
      const start = performance.now();
      for (const line of splitter.push(decoder.decode(chunk.value, { stream: true }))) {
        if (source.pod) {
          add(source.pod, line);
          continue;
        }
        const entry = JSON.parse(line);
        if (!entry.event) add(entry.pod, entry.line);
        else if (entry.pod) entries.push(entry);
        else if (entry.event === "end") complete = true;
      }
      deliver();
      if (source.pod) on.partial(splitter.rest);
      quiet = setTimeout(release, QUIET);
      busy += performance.now() - start;
      if (busy > BUSY && !globalThis.document?.hidden) { // timers hardly run in hidden tabs
        await new Promise((done) => setTimeout(done));
        busy = 0;
      }
    }
  }

  connect();
  return { reopen: connect, close };
}

/** What a refused request means for the log. */
async function refusal(res, follow) {
  const body = await res.json().catch(() => null);
  if (res.status === 401) globalThis.dispatchEvent?.(new CustomEvent("flotilla:unauthorized"));
  if (res.status === 401 || res.status === 403) return ["denied"];
  // The server answers in JSON. Plain text comes from an agent that has no
  // log file: the instance has not printed anything yet.
  if (res.status === 404 && body) return ["gone"];
  if (res.status === 404 || res.status === 400) return [follow ? "waiting" : "ended"];
  return ["lost", body?.message];
}
