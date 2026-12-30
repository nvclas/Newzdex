import { api } from "../api.js";
import { h, replace } from "../dom.js";
import * as format from "../format.js";
import { button, run } from "../ui.js";
import { rich, t } from "../i18n.js";

const PAGE = 50;

// Log of rejections, for finding false alarms of the filters.
export async function showRejects(app) {
  const list = h("div");
  const filter = h("select", { "aria-label": t("rejects.reason"), onchange: () => run(null, load) },
    h("option", { value: "" }, t("rejects.all")),
    format.REASONS.map((value) => h("option", { value }, format.reason(value))));

  const fetchPage = (offset) => api.get("/rejects", { reason: filter.value, limit: PAGE, offset });
  async function load() {
    const { total, rejects } = await fetchPage(0);
    if (!app.active()) return;
    if (!total) return replace(list, h("p", { class: "empty" }, t("rejects.none")));
    const rows = h("ul", { class: "rows" }, rejects.map(row));
    let shown = rejects.length;
    const more = button(t("common.more"), (self) => run(self, async () => {
      const next = await fetchPage(shown);
      rows.append(...next.rejects.map(row));
      shown += next.rejects.length;
      more.hidden = next.rejects.length < PAGE;
    }), "quiet");
    more.hidden = shown >= total;
    replace(list, rows, h("div", { class: "empty" }, more));
  }

  await load();
  if (!app.active()) return;
  replace(app.view, h("div", { class: "stack" },
    h("h1", {}, t("rejects.title")),
    h("p", {}, rich("rejects.text", { link: h("a", { href: "#/settings/filter" }, t("settings.filter")) })),
    h("div", { class: "toolbar" }, h("a", { href: "#/search?junk=true" }, t("rejects.kept")), filter), list));
}

function row(reject) {
  return h("li", {}, h("span", {}, reject.name), reject.detail && h("p", { class: "hint" }, reject.detail),
    h("div", { class: "meta" }, reject.reasons.map((reason) => h("span", { class: "badge" }, format.reason(reason))),
      h("span", {}, format.age(reject.time)), h("span", {}, reject.group), h("span", {}, reject.poster)));
}
