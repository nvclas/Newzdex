import { api } from "../api.js";
import { h, replace } from "../dom.js";
import * as format from "../format.js";
import { button, loading, run } from "../ui.js";
import { FILTERS, activeCount, activeFilters, loadChoices, openFilters } from "./searchfilters.js";
import { rich, t } from "../i18n.js";

const PAGE = 50;
const SORTS = [["relevance", t("search.sort.relevance")], ["posted", t("search.sort.posted")], ["size", t("search.sort.size")], ["name", t("search.sort.name")]];

// Search page. With junk=true the same view shows what was filtered out.
export async function showSearch(app, { params }) {
  const state = {
    q: params.get("q") ?? "",
    category: params.get("category") ?? "",
    sort: params.get("sort") ?? "",
    junk: params.get("junk") === "true" && app.session.user.role === "admin",
    ...Object.fromEntries(FILTERS.map((name) => [name, params.get(name) ?? ""])),
  };
  const query = (extra) => {
    const all = { ...state, ...extra };
    all.sort ||= all.q && !all.junk ? "relevance" : "";
    if (all.sort === "name") all.order = "asc";
    return Object.fromEntries(Object.entries(all).filter(([, value]) => value));
  };

  const list = h("div");
  async function load() {
    loading(list);
    const page = await api.get("/releases", query({ limit: PAGE }));
    if (activeCount(state)) await loadChoices(); // for the label
    if (app.active()) replace(list, results(app, page, state, query, change));
  }
  function change(next) {
    Object.assign(state, next);
    const address = new URLSearchParams(Object.entries(state).filter(([, value]) => value)).toString();
    history.pushState(null, "", `#/search${address && `?${address}`}`);
    run(null, load);
  }

  app.masthead.append(searchBand(state, change));
  replace(app.view, state.junk && h("div", { class: "stack" }, h("h1", {}, t("junk.title")),
    h("p", { class: "hint" }, rich("junk.text", { link: h("a", { href: "#/settings/filter" }, t("settings.filter")) })),
    h("p", { class: "hint" }, rich("junk.mistakes", { link: h("a", { href: "#/rejects" }, t("rejects.title")) })),
    h("span")), list);
  await load();
}

function searchBand(state, change) {
  const input = h("input", {
    type: "search", name: "q", value: state.q, "aria-label": t("search.terms"), autocomplete: "off",
    placeholder: t("search.placeholder"), autofocus: matchMedia("(pointer: fine)").matches,
  });
  const chips = [["", t("search.all")], ...format.CATEGORIES.map((id) => [id, format.category(Number(id))])]
    .map(([id, name]) => h("button", {
      type: "button", "aria-pressed": String(state.category === id),
      onclick: (event) => {
        chips.forEach((chip) => chip.setAttribute("aria-pressed", String(chip === event.currentTarget)));
        change({ category: id, q: input.value.trim() });
      },
    }, name));
  return h("div", { class: "searchband" },
    h("form", { role: "search", onsubmit: (event) => { event.preventDefault(); input.blur(); change({ q: input.value.trim() }); } },
      input, h("button", { class: "button" }, t("search.submit"))),
    h("div", { class: "chips", role: "group", "aria-label": t("search.category") }, chips));
}

function results(app, page, state, query, change) {
  const chosen = activeCount(state);
  const open = (self) => run(self, () => openFilters(state,
    async (filters) => (await api.get("/releases", query({ ...filters, limit: 1 }))).total,
    (filters) => change({ ...filters, q: app.masthead.querySelector("input[name=q]").value.trim() })));
  const toolbar = (sort) => [
    h("div", { class: "toolbar" }, h("p", { class: "hint" }, t("search.results", { n: page.total })),
      h("div", { class: "buttons" }, button(chosen ? t("search.filter_count", { n: chosen }) : t("search.filter"), open, "small quiet"), sort)),
    activeFilters(state, change),
  ];
  if (page.total === 0) return [(chosen > 0 || state.q || state.category) && toolbar(), emptyState(app, state)];
  const rows = h("ul", { class: "rows results" }, page.releases.map(resultRow));
  const sort = h("select", { "aria-label": t("search.sorting"), onchange: (event) => change({ sort: event.target.value }) },
    SORTS.filter(([value]) => value !== "relevance" || state.q).map(([value, label]) => h("option", { value }, label)));
  sort.value = state.sort || (state.q && !state.junk ? "relevance" : "posted");

  let shown = page.releases.length;
  const more = button(t("common.more"), (self) => run(self, async () => {
    const next = await api.get("/releases", query({ limit: PAGE, offset: shown }));
    rows.append(...next.releases.map(resultRow));
    shown += next.releases.length;
    more.hidden = next.releases.length < PAGE;
  }), "quiet");
  more.hidden = shown >= page.total;

  return [
    toolbar(sort), rows, h("div", { class: "empty" }, more),
  ];
}

function resultRow(release) {
  return h("li", {},
    h("div", { class: "title" },
      h("a", { class: "name", href: `#/release/${release.guid}` }, release.name),
      release.junk
        ? h("div", { class: "reasons" }, release.junk.map(({ reason, detail }) => h("span", { class: "badge", title: detail },
          format.reason(reason) + (reason === "incomplete" ? ` (${format.percent(release.completion)})` : ""))))
        : h("p", { class: "tags" }, format.tags(release.attributes).join(" · "))),
    h("div", { class: "cells" },
      h("span", {}, format.category(release.category)),
      h("span", {}, format.size(release.size)),
      h("span", { title: format.dateTime(release.posted) }, format.age(release.posted))),
    h("a", { class: `button small get ${release.junk ? "quiet" : ""}`, href: `/api/v1/releases/${release.guid}/nzb`, "aria-label": t("search.download", { name: release.name }) }, "NZB"));
}

function emptyState(app, state) {
  const { session } = app;
  if (activeCount(state)) {
    return h("div", { class: "empty" }, h("h2", {}, t("search.none")),
      h("p", {}, t("search.none_filtered")));
  }
  if (state.q || state.category) {
    return h("div", { class: "empty" }, h("h2", {}, t("search.none")),
      h("p", {}, rich("search.none_text", { example: h("code", {}, "debian -netinst") })));
  }
  if (state.junk) return h("div", { class: "empty" }, h("p", {}, t("junk.none")));
  if (session.user.role !== "admin") {
    return h("div", { class: "empty" }, h("h2", {}, t("search.empty")), h("p", {}, t("search.empty_user")));
  }
  if (!session.configured) {
    return h("div", { class: "empty" }, h("h2", {}, t("search.no_provider")),
      h("p", {}, t("search.no_provider_text")),
      h("a", { class: "button", href: "#/setup" }, t("search.set_up_provider")));
  }
  return h("div", { class: "empty" }, h("h2", {}, t("search.empty")),
    h("p", {}, t("search.empty_admin")),
    h("a", { class: "button", href: "#/stock" }, t("search.to_stock")));
}
