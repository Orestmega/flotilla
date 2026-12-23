// Ranking for the command palette. No imports, so it can be tested with
// plain Node (see pkg/ui/jstest).

const fold = (s) => String(s || "").toLowerCase().replace(/[’ʼ`]/g, "'");

/**
 * score(item, query) says how well an item {label, group, hint} matches: 0 is
 * not at all. The start of the name counts most, then the start of a word in
 * it, then anywhere in it, then its group and hint. Several words must all match.
 */
export function score(item, query) {
  const words = fold(query).split(/\s+/).filter(Boolean);
  if (!words.length) return 1;
  const label = fold(item.label), rest = `${fold(item.group)} ${fold(item.hint)}`;
  let total = 0;
  for (const w of words) {
    const at = label.indexOf(w);
    let s = 0;
    if (label === w) s = 100;
    else if (at === 0) s = 80;
    else if (at > 0 && /[\s\-_.:/]/.test(label[at - 1])) s = 60;
    else if (at > 0) s = 40;
    else if (rest.includes(w)) s = 10;
    if (!s) return 0;
    total += s;
  }
  return total / words.length;
}

/**
 * rank(items, query) returns the matching items, best first, with items of
 * one group kept together: groups follow each other by their best match.
 */
export function rank(items, query) {
  if (!fold(query).trim()) return items;
  const groups = new Map();
  items.forEach((item, i) => {
    const s = score(item, query);
    if (!s) return;
    if (!groups.has(item.group)) groups.set(item.group, { best: 0, first: i, hits: [] });
    const g = groups.get(item.group);
    g.best = Math.max(g.best, s);
    g.hits.push({ item, s, i });
  });
  return [...groups.values()]
    .sort((a, b) => b.best - a.best || a.first - b.first)
    .flatMap((g) => g.hits.sort((a, b) => b.s - a.s || a.item.label.length - b.item.label.length || a.i - b.i).map((x) => x.item));
}

/** marks(label, query) splits a label into [text, isMatch] pieces for highlighting. */
export function marks(label, query) {
  const words = fold(query).split(/\s+/).filter(Boolean);
  const low = fold(label);
  const hit = new Array(label.length).fill(false);
  for (const w of words) {
    const at = low.indexOf(w);
    if (at >= 0) hit.fill(true, at, at + w.length);
  }
  const out = [];
  for (let i = 0; i < label.length; i++) {
    const last = out[out.length - 1];
    if (last && last[1] === hit[i]) last[0] += label[i];
    else out.push([label[i], hit[i]]);
  }
  return out;
}
