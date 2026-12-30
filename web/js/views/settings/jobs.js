import { api } from "../../api.js";
import { h } from "../../dom.js";
import { field, form, toast } from "../../ui.js";
import { rich, t } from "../../i18n.js";

const count = (label, name, value, hint, extra) => field({ label, name, type: "number", min: "0", value, hint, ...extra });
const pair = (...fields) => h("div", { class: "pair" }, fields);

function pace(title, text, name, { minutes, connections }) {
  return [h("h2", {}, title), h("p", { class: "hint" }, text),
    pair(count(t("jobs.every"), `${name}.minutes`, minutes, t("jobs.every_hint")),
      count(t("jobs.connections"), `${name}.connections`, connections, "0 nutzt alle"))];
}

// "live.minutes" becomes { live: { minutes } }
function nest(data) {
  const result = {};
  for (const [name, value] of Object.entries(data)) {
    const [section, key] = name.split(".");
    if (key) (result[section] ??= {})[key] = value;
    else result[name] = value;
  }
  return result;
}

export async function jobsPanel() {
  const { jobs, provider, checker } = await api.get("/settings");
  return [
    h("p", {}, t("jobs.text", { n: provider.connections })),
    checker.host && h("p", {}, t("jobs.checker_text", { n: checker.connections })),
    form(t("common.save"), async (data) => {
      await api.put("/settings/jobs", nest(data));
      toast(t("common.saved"));
    }, [
      pace(t("job.live"), t("jobs.live_text"), "live", jobs.live),
      pace(t("job.backfill"), t("jobs.backfill_text"), "backfill", jobs.backfill),
      h("p", { class: "label" }, t("jobs.per_run")),
      pair(count(t("jobs.headers"), "backfill_headers", jobs.backfill_headers), count(t("jobs.days"), "backfill_run_days", jobs.backfill_run_days),
        count(t("jobs.minutes"), "backfill_run_minutes", jobs.backfill_run_minutes)),
      h("p", { class: "hint" }, rich("jobs.limits_hint", { link: h("a", { href: "#/settings/groups" }, t("settings.groups")) })),
      pair(field({ label: t("jobs.from"), name: "backfill_from", type: "time", value: jobs.backfill_from }), field({ label: t("jobs.until"), name: "backfill_until", type: "time", value: jobs.backfill_until })),
      h("p", { class: "hint" }, t("jobs.window_hint")),
      pace(t("job.check"), t("jobs.check_text"), "check", jobs.check),
      h("h2", {}, t("jobs.consideration")),
      count(t("jobs.busy"), "busy_connections", jobs.busy_connections, t("jobs.busy_hint")),
      count(t("jobs.load"), "max_load", jobs.max_load, t("jobs.load_hint"), { step: "any" }),
    ]),
  ];
}
