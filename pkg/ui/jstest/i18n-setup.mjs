// Loads the dashboard's translations outside a browser, for the tests. Run them with
//   node --test "pkg/ui/jstest/*.test.mjs"
const saved = new Map();
Object.defineProperty(globalThis, "localStorage", {
  configurable: true,
  value: {
    getItem: (key) => saved.get(key) ?? null,
    setItem: (key, value) => { saved.set(key, String(value)); },
  },
});
globalThis.document ??= { documentElement: {} }; // setLang() sets <html lang>

export const i18n = await import("../static/js/i18n.js");

/** Runs fn with the dashboard switched to a language ("uk" or "en"). */
export function inLang(code, fn) {
  const before = i18n.lang();
  i18n.setLang(code);
  try {
    return fn();
  } finally {
    i18n.setLang(before);
  }
}
