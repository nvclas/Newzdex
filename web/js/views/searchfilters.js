import { api } from "../api.js";
import { h, replace } from "../dom.js";
import * as format from "../format.js";
import { button, field, run } from "../ui.js";
import { t } from "../i18n.js";

// Search filters. Their names are also the parameters of the API and appear in the
// address as they are; a comma separates several values.
const FACETS = { language: t("filter.language"), resolution: t("filter.resolution"), source: t("filter.source"), codec: t("filter.codec"), hdr: t("filter.hdr"), audio: t("filter.audio") };
const RARE = ["codec", "hdr", "audio"]; // are collapsed
export const FILTERS = [...Object.keys(FACETS), "release_group", "group", "min_size", "max_size", "max_age"];

const maxAge = (days) => (days === 365 ? t("filter.max_year") : t("filter.max_days", { n: days }));
const AGES = [["", t("filter.any")], ...[1, 7, 30, 90, 365].map((days) => [String(days), maxAge(days)])];
const COMMON = 6; // this many values are visible right away
const GB = 1e9;

let choices; // only changes with the program or the groups

const split = (text) => (text ?? "").split(",").map((part) => part.trim()).filter(Boolean);
const gigabytes = (bytes) => (bytes ? String(Number(bytes) / GB) : "");

function valueLabel(name, value) {
  if (name === "language") return format.language(value);
  if (value === "2160p") return "4K (2160p)";
  return choices?.facets.find((facet) => facet.name === name)?.values.find((known) => known.value === value)?.label ?? value;
}

export async function loadChoices() {
  choices = await api.get("/filters");
}

export const activeCount = (state) => chipList(state).length;

function chipList(state) {
  const chips = [];
  for (const name of [...Object.keys(FACETS), "release_group"]) {
    const values = split(state[name]);
    for (const value of values) {
      chips.push([name === "release_group" ? t("filter.group_chip", { name: value }) : valueLabel(name, value), { [name]: values.filter((other) => other !== value).join(",") }]);
    }
  }
  if (state.group) chips.push([state.group, { group: "" }]);
  if (state.min_size) chips.push([t("filter.min_chip", { size: format.size(state.min_size) }), { min_size: "" }]);
  if (state.max_size) chips.push([t("filter.max_chip", { size: format.size(state.max_size) }), { max_size: "" }]);
  if (state.max_age) chips.push([maxAge(Number(state.max_age)), { max_age: "" }]);
  return chips;
}

export const cleared = () => Object.fromEntries(FILTERS.map((name) => [name, ""]));

// What narrows down the search at the moment, each can be removed with one tap.
export function activeFilters(state, change) {
  const chips = chipList(state);
  if (!chips.length) return null;
  return h("div", { class: "active", role: "group", "aria-label": t("filter.active") },
    chips.map(([label, without]) => h("button", { type: "button", "aria-label": t("filter.remove", { label }), onclick: () => change(without) }, label, h("span", { "aria-hidden": "true" }, "×"))),
    chips.length > 1 && h("button", { type: "button", class: "all", onclick: () => change(cleared()) }, t("filter.clear_all")));
}

function facetPicker(facet, chosen) {
  const long = facet.values.length > COMMON + 2;
  const values = [...facet.values];
  if (long) values.sort((a, b) => chosen.includes(b.value) - chosen.includes(a.value)); // a selected value stays in front of "More"
  const visible = Math.max(COMMON, chosen.length);
  const picks = values.map(({ value }, index) => h("label", { class: "pick", hidden: long && index >= visible },
    h("input", { type: "checkbox", name: facet.name, value, checked: chosen.includes(value) }), h("span", {}, valueLabel(facet.name, value))));
  const more = picks.some((pick) => pick.hidden) && button(t("filter.more"), (self) => {
    const next = picks.find((pick) => pick.hidden);
    picks.forEach((pick) => { pick.hidden = false; });
    self.remove();
    next.querySelector("input").focus();
  }, "small quiet");
  return h("fieldset", {}, h("legend", {}, FACETS[facet.name]), h("div", { class: "picks" }, picks, more));
}

function read(form) {
  const data = new FormData(form);
  const bytes = (name) => (Number(data.get(name)) > 0 ? String(Math.round(Number(data.get(name)) * GB)) : "");
  return {
    ...Object.fromEntries(Object.keys(FACETS).map((name) => [name, data.getAll(name).join(",")])),
    release_group: split(data.get("release_group")).join(","), group: data.get("group") ?? "",
    min_size: bytes("min_size"), max_size: bytes("max_size"), max_age: data.get("max_age"),
  };
}

// Opens the selection. count counts the results for a selection, apply takes it
// over.
export async function openFilters(state, count, apply) {
  await loadChoices();
  const picker = (name) => facetPicker(choices.facets.find((facet) => facet.name === name), split(state[name]));
  const submit = h("button", { class: "button" }, t("filter.show"));
  let latest = 0;
  let timer;
  const recount = () => {
    clearTimeout(timer);
    timer = setTimeout(() => run(null, async () => {
      const mine = ++latest;
      const total = await count(read(form));
      if (mine === latest) submit.textContent = t("filter.show_results", { n: total });
    }), 200);
  };
  const newsgroups = [["", t("filter.all")], ...choices.newsgroups.map((name) => [name, name])];
  const build = (current) => [
    ...["language", "resolution", "source"].map(picker),
    field({ label: t("filter.release_group"), name: "release_group", value: current.release_group, placeholder: "xyz", autocomplete: "off", autocapitalize: "none", hint: t("filter.release_group_hint") }),
    h("div", { class: "pair" },
      field({ label: t("filter.min_size"), name: "min_size", type: "number", min: "0", step: "any", inputmode: "decimal", value: gigabytes(current.min_size) }),
      field({ label: t("filter.max_size"), name: "max_size", type: "number", min: "0", step: "any", inputmode: "decimal", value: gigabytes(current.max_size) })),
    field({ label: t("filter.age"), name: "max_age", options: AGES, value: AGES.some(([days]) => days === current.max_age) ? current.max_age : "" }),
    choices.newsgroups.length > 1 && field({ label: t("filter.newsgroup"), name: "group", options: newsgroups, value: current.group }),
    h("details", { open: RARE.some((name) => current[name]) }, h("summary", {}, t("filter.rare")), h("div", { class: "stack" }, RARE.map(picker))),
  ];
  const body = h("div", { class: "body stack" }, build(state));
  const form = h("form", {
    oninput: recount,
    onsubmit: (event) => { event.preventDefault(); const next = read(form); dialog.close(); apply(next); },
  },
  h("header", {}, h("h2", {}, t("filter.title")), button(t("common.close"), () => dialog.close(), "small quiet")),
  body,
  h("footer", {}, submit, button(t("filter.reset"), () => { state = cleared(); replace(body, build(state)); recount(); }, "quiet")));
  const dialog = h("dialog", { class: "sheet", "aria-label": t("filter.title"), onclose: () => { clearTimeout(timer); dialog.remove(); },
    onclick: (event) => { if (event.target === dialog) dialog.close(); } }, form);
  document.body.append(dialog);
  dialog.showModal();
  recount();
}
