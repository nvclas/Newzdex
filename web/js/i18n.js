// Languages of the interface. All texts live in /locales/<language>.json, the
// server uses the same files for its messages. They are loaded before any view
// runs, so views may use them in constants. Changing the language reloads the page.

export const LANGUAGES = { de: "Deutsch", en: "English" };
const FALLBACK = "en";
const KEY = "language";

const preferred = navigator.languages?.length ? navigator.languages : [navigator.language ?? FALLBACK];
const known = (code) => Object.hasOwn(LANGUAGES, code ?? "");

function read() {
  try { return localStorage.getItem(KEY); } catch { return null; }
}

// What was picked by hand; empty follows the browser.
export const picked = known(read()) ? read() : "";
export const language = picked || preferred.map((tag) => tag.slice(0, 2).toLowerCase()).find(known) || FALLBACK;
// With region, if the browser names one: "en-GB" writes dates differently from "en-US"
export const locale = preferred.find((tag) => tag.toLowerCase().startsWith(language)) ?? language;

const texts = await (await fetch(`/locales/${language}.json`)).json();
document.documentElement.lang = language;

export function pick(code) {
  try {
    if (known(code)) localStorage.setItem(KEY, code);
    else localStorage.removeItem(KEY);
  } catch { /* without storage the browser's language stays */ }
  location.reload();
}

const numbers = new Intl.NumberFormat(locale);
const show = (value) => (typeof value === "number" ? numbers.format(value) : String(value));

// Some texts have two forms; which one applies depends on the argument n.
function template(key, args) {
  const text = texts[key] ?? key;
  return typeof text === "string" ? text : text[args.n === 1 ? "one" : "other"];
}

// t("common.save") or t("stock.group_reach", { date: "…" })
export function t(key, args = {}) {
  return template(key, args).replace(/\{(\w+)\}/g, (all, name) => (name in args ? show(args[name]) : all));
}

// Like t, but the arguments may be elements, for links in the middle of a sentence.
// Returns a list for h().
export function rich(key, args) {
  return template(key, args).split(/\{(\w+)\}/).map((part, index) => {
    if (index % 2 === 0) return part;
    return args[part] instanceof Node ? args[part] : show(args[part]);
  });
}
