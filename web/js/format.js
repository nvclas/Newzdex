// Numbers, sizes, times and names in the chosen language
import { language as chosen, locale, t } from "./i18n.js";

const whole = new Intl.NumberFormat(locale);
const short = new Intl.NumberFormat(locale, { maximumSignificantDigits: 3 });
const compact = new Intl.NumberFormat(locale, { notation: "compact", maximumSignificantDigits: 3 });
const share = new Intl.NumberFormat(locale, { style: "percent", maximumFractionDigits: 1 });
const relative = new Intl.RelativeTimeFormat(locale, { numeric: "always" });
const dayFormat = new Intl.DateTimeFormat(locale, { dateStyle: "medium" });
const timeFormat = new Intl.DateTimeFormat(locale, { dateStyle: "medium", timeStyle: "short" });
const clockFormat = new Intl.DateTimeFormat(locale, { timeStyle: "short" });

export const number = (value) => whole.format(value);
export const bigNumber = (value) => (value < 100_000 ? whole.format(value) : compact.format(value));
export const date = (seconds) => dayFormat.format(seconds * 1000);
export const dateTime = (seconds) => timeFormat.format(seconds * 1000);
export const clock = (seconds) => clockFormat.format(seconds * 1000);

// rounded down, so that 99.96 % does not look complete
export const percent = (value) => share.format(Math.floor(value * 10) / 1000);

export function size(bytes) {
  const units = ["B", "KB", "MB", "GB", "TB", "PB"];
  let unit = 0;
  while (bytes >= 1000 && unit < units.length - 1) {
    bytes /= 1000;
    unit++;
  }
  return `${short.format(unit ? bytes : Math.round(bytes))} ${units[unit]}`;
}

export function age(seconds) {
  const passed = Math.max(0, Date.now() / 1000 - seconds);
  if (passed < 60) return t("time.now");
  if (passed < 3600) return relative.format(-Math.floor(passed / 60), "minute");
  if (passed < 48 * 3600) return relative.format(-Math.floor(passed / 3600), "hour");
  return relative.format(-Math.floor(passed / 86400), "day");
}

export function until(seconds) {
  const minutes = Math.ceil((seconds - Date.now() / 1000) / 60);
  return minutes <= 1 ? t("time.soon") : relative.format(minutes, "minute");
}

export function duration(seconds) {
  const minutes = Math.round(seconds / 60);
  if (minutes < 2) return t("time.seconds", { n: seconds });
  return minutes < 60 ? t("time.minutes", { n: minutes }) : t("time.hours", { hours: Math.floor(minutes / 60), minutes: minutes % 60 });
}

// Parent categories in the order in which people look for them
export const CATEGORIES = ["2000", "5000", "3000", "4000", "7000", "1000", "8000", "6000"];
const DETAILED = [2030, 2040, 2045, 3010, 3020, 3030, 3040, 4010, 4020, 4030, 4050, 4070, 5030, 5040, 5045, 5060, 5070, 7010, 7020, 7030];

export function category(id) {
  const parent = String(Math.floor(id / 1000) * 1000);
  const name = t(`category.${CATEGORIES.includes(parent) ? parent : "8000"}`);
  return DETAILED.includes(id) ? `${name} ${t(`category.${id}`)}` : name;
}

export const REASONS = ["incomplete", "irreparable", "too_small", "obfuscated", "garbled", "no_payload", "suspicious", "bait", "implausible",
  "mislabeled", "password", "damaged", "unavailable", "duplicate", "blocked", "excluded", "unwanted", "unchecked"];
export const reason = (name) => (REASONS.includes(name) ? t(`reason.${name}`) : name);

const languages = new Intl.DisplayNames([chosen], { type: "language" });
export function language(code) {
  try { return languages.of(code); } catch { return code; }
}

// Attributes in the order in which they matter when choosing
export function tags(a) {
  return [a.resolution, a.source, a.codec, a.hdr, [a.audio, a.channels].filter(Boolean).join(" "),
    ...a.languages.map(language), a.multi && a.languages.length < 2 && t("release.multi"), a.version].filter(Boolean);
}
