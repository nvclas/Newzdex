import { api } from "../../api.js";
import { h } from "../../dom.js";
import { rich, t } from "../../i18n.js";
import { button, confirmDialog, field, form, run, toast, toggle } from "../../ui.js";

// Suggestions for the block list. A click enters the poster, saving happens with the
// form.
function suspectList(suspects) {
  if (!suspects.length) return null;
  const block = (poster) => (self) => run(self, async () => {
    const list = document.querySelector("textarea[name=blocked_posters]");
    list.value = [...list.value.split("\n").filter(Boolean), poster].join("\n");
    self.replaceWith(h("span", { class: "hint" }, t("rules.suspect_added")));
  });
  return h("div", { class: "field" }, h("span", { class: "label" }, t("rules.suspects")),
    h("p", { class: "hint" }, t("rules.suspects_text")),
    h("ul", { class: "rows found" }, suspects.map((x) => h("li", {},
      h("div", {}, x.poster, h("p", { class: "hint number" }, t("rules.suspect_share", { fakes: x.fakes, releases: x.releases }))),
      button(t("rules.block"), block(x.poster), "small quiet")))));
}

// Asks before new terms make part of the index disappear.
async function agreed({ include, purge_after_days: days, purge_at_once: atOnce }) {
  if (!include.length) return true;
  const { matching, total } = await api.post("/settings/filter/preview", { include });
  if (matching === total) return true;
  const fate = atOnce ? t("rules.narrow_at_once") : days > 0 ? t("rules.narrow_delete", { n: days }) : t("rules.narrow_keep");
  return confirmDialog(t("rules.narrow"),
    `${t("rules.narrow_text", { n: matching, total })} ${fate}`, t("rules.narrow_confirm"));
}

export async function filterPanel() {
  const [{ filter }, suspects] = await Promise.all([api.get("/settings"), api.get("/posters")]);
  let saved = filter.include.join("\n");
  return [
    h("p", {}, rich("rules.text", { link: h("a", { href: "#/search?junk=true" }, t("rules.view_junk")) })),
    form(t("common.save"), async (data) => {
      const include = data.include.join("\n");
      if (include !== saved && !await agreed(data)) return;
      await api.put("/settings/filter", data);
      saved = include;
      toast(t("common.saved"));
    }, [
      field({ label: t("rules.include"), name: "include", type: "lines", value: filter.include, placeholder: "german", hint: rich("rules.include_hint", { example: h("code", {}, "german 2160p -xvid") }) }),
      h("h2", {}, t("rules.sorting_out")),
      field({ label: t("rules.min_completion"), name: "min_completion", type: "number", min: "0", max: "100", step: "any", value: filter.min_completion, hint: t("rules.min_completion_hint") }),
      toggle({ label: t("rules.irreparable"), name: "irreparable", checked: filter.irreparable, hint: t("rules.irreparable_hint") }),
      field({ label: t("rules.min_size"), name: "min_size_mb", type: "number", min: "0", step: "any", value: filter.min_size_mb, hint: t("rules.min_size_hint") }),
      toggle({ label: t("rules.unreadable"), name: "unreadable", checked: filter.unreadable, hint: t("rules.unreadable_hint") }),
      toggle({ label: t("rules.resolve"), name: "resolve", checked: filter.resolve, hint: t("rules.resolve_hint") }),
      toggle({ label: t("rules.no_payload"), name: "no_payload", checked: filter.no_payload, hint: t("rules.no_payload_hint") }),
      toggle({ label: t("rules.implausible"), name: "implausible", checked: filter.implausible, hint: t("rules.implausible_hint") }),
      toggle({ label: t("rules.duplicates"), name: "duplicates", checked: filter.duplicates, hint: t("rules.duplicates_hint") }),
      h("h2", {}, t("rules.check")),
      toggle({ label: t("rules.samples"), name: "check_contents", checked: filter.check_contents, hint: t("rules.samples_hint") }),
      toggle({ label: t("rules.hide_unchecked"), name: "hide_unchecked", checked: filter.hide_unchecked }),
      toggle({ label: t("rules.password"), name: "password", checked: filter.password }),
      toggle({ label: t("rules.broken"), name: "broken", checked: filter.broken, hint: t("rules.broken_hint") }),
      toggle({ label: t("rules.suspicious"), name: "suspicious", checked: filter.suspicious, hint: t("rules.suspicious_hint") }),
      h("h2", {}, t("rules.cleanup")),
      field({ label: t("rules.posters"), name: "blocked_posters", type: "lines", value: filter.blocked_posters, placeholder: "spam@example.org", hint: t("rules.posters_hint") }),
      suspectList(suspects),
      field({ label: t("rules.exclude"), name: "exclude", type: "lines", value: filter.exclude, placeholder: t("rules.exclude_example"), hint: t("rules.exclude_hint") }),
      field({ label: t("rules.purge"), name: "purge_after_days", type: "number", min: "0", value: filter.purge_after_days, hint: t("rules.purge_hint") }),
      toggle({ label: t("rules.at_once"), name: "purge_at_once", checked: filter.purge_at_once, hint: t("rules.at_once_hint") }),
    ]),
  ];
}
