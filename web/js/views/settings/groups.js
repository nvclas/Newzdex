import { api } from "../../api.js";
import { h, replace } from "../../dom.js";
import * as format from "../../format.js";
import { button, confirmDialog, field, run, toast, toggle } from "../../ui.js";
import { t } from "../../i18n.js";

const DEFAULT_DAYS = 7;

export async function groupManager() {
  const chosen = h("div");
  const reload = async () => replace(chosen, chosenGroups(await api.get("/groups"), reload));
  await reload();
  return h("div", { class: "stack" }, finder(reload), chosen);
}

function finder(reload) {
  const found = h("div");
  const add = (name) => (self) => run(self, async () => {
    await api.post("/groups", { name, enabled: true, backfill_days: DEFAULT_DAYS });
    self.replaceWith(h("span", { class: "good" }, t("groups.added")));
    await reload();
  });
  const search = async (text) => {
    // Full names can be entered as well if the server does not provide a list
    const { groups, listed } = await api.get("/settings/provider/groups", { q: text });
    if (!groups.length) {
      const direct = text.includes(".") && button(t("groups.add_anyway", { name: text }), add(text), "quiet");
      return replace(found, h("p", { class: "hint" }, t("groups.not_found")), direct);
    }
    replace(found, !listed && h("p", { class: "hint" }, t("groups.unlisted")), h("ul", { class: "rows found" }, groups.map((group) => h("li", {},
      h("div", {}, group.name, h("p", { class: "hint number" }, t("groups.articles", { count: format.bigNumber(group.articles) }))),
      button(t("groups.add"), add(group.name), "small quiet")))));
  };
  const entry = field({ label: t("groups.search"), name: "q", type: "search", placeholder: "linux", minlength: "3", required: true, autocapitalize: "none" });
  const submit = h("button", { class: "button" }, t("search.submit"));
  return h("div", { class: "stack" },
    h("form", { class: "stack", onsubmit: (event) => { event.preventDefault(); run(submit, () => search(event.target.elements.q.value.trim())); } },
      entry, h("div", { class: "buttons" }, submit)),
    found);
}

function chosenGroups(groups, reload) {
  if (!groups.length) return h("p", { class: "hint" }, t("groups.none"));
  const everyone = h("div");
  const compare = () => groups.length > 1 && replace(everyone, everyGroup(groups, reload));
  compare();
  return h("section", { class: "stack" }, h("h2", {}, t("groups.chosen")),
    h("p", { class: "hint" }, t("groups.text")),
    everyone,
    h("ul", { class: "rows" }, groups.map((group) => groupRow(group, reload, compare))));
}

const whole = (value) => Math.max(0, Math.floor(Number(value)));

const amount = (before, after, hint, input) => h("label", { class: "days", title: hint }, before,
  h("input", { type: "number", min: "0", ...input }), after);

const amounts = (input) => h("div", { class: "limits" },
  amount(t("groups.back"), t("groups.days"), t("groups.days_hint"), input("backfill_days")),
  amount(t("groups.at_most"), t("groups.headers"), t("groups.headers_hint"), input("backfill_headers")));

// everyGroup sets the limits of all groups at once. Where the groups differ, the field
// is empty, and whatever is empty stays as it is.
function everyGroup(groups, reload) {
  const same = (key) => groups.every((group) => group[key] === groups[0][key]);
  const mixed = !same("backfill_days") || !same("backfill_headers");
  const submit = h("button", { class: "button small" }, t("groups.apply"));
  const save = (form) => run(submit, async () => {
    const filled = [...new FormData(form)].filter(([, value]) => value !== "");
    await api.put("/groups", Object.fromEntries(filled.map(([key, value]) => [key, whole(value)])));
    toast(t("common.saved"));
    await reload();
  });
  return h("form", { class: "grouprow everyone", onsubmit: (event) => { event.preventDefault(); save(event.target); } },
    h("strong", {}, t("groups.everyone")), submit,
    amounts((key) => ({ name: key, value: same(key) ? String(groups[0][key]) : "", placeholder: "–" })),
    mixed && h("p", { class: "hint" }, t("groups.mixed_hint")));
}

function groupRow(group, reload, compare) {
  const save = (change) => run(null, async () => {
    Object.assign(group, change);
    await api.put(`/groups/${encodeURIComponent(group.name)}`, { name: group.name, enabled: group.enabled, backfill_days: group.backfill_days, backfill_headers: group.backfill_headers });
    compare();
    toast(t("common.saved"));
  });
  const remove = async () => {
    if (!await confirmDialog(t("groups.remove_title", { name: group.name }), t("groups.remove_text"), t("groups.remove"))) return;
    await run(null, async () => { await api.delete(`/groups/${encodeURIComponent(group.name)}`); await reload(); });
  };
  const active = toggle({ label: t("groups.enabled"), checked: group.enabled, onchange: ({ target }) => save({ enabled: target.checked }) });
  return h("li", { class: "grouprow" },
    h("div", {}, h("strong", {}, group.name), group.error && h("p", { class: "bad" }, group.error)),
    button(t("groups.remove"), remove, "small quiet"),
    amounts((key) => ({ value: String(group[key]), onchange: ({ target }) => save({ [key]: whole(target.value) }) })),
    active);
}
