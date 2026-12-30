import { api } from "../api.js";
import { h, replace } from "../dom.js";
import * as format from "../format.js";
import { button, progress, run } from "../ui.js";
import { rich, t } from "../i18n.js";

const REFRESH = 2500;
const JOBS = { live: t("job.live"), backfill: t("job.backfill"), check: t("job.check"), titles: t("job.titles") };
// Index: what the indexer is doing and what it has.
export async function showStock(app) {
  const now = h("section", { class: "now", "aria-label": t("settings.jobs") });
  const rest = h("div");
  replace(app.view, now, rest);

  async function refresh() {
    const status = await api.get("/status");
    if (!app.active()) return;
    // do not swap buttons under the finger
    if (!now.contains(document.activeElement) || !document.activeElement.matches(":disabled")) replace(now, activity(status, refresh));
    replace(rest, figures(status.stats), groups(status.groups, status.include), junk(status.stats));
  }
  await refresh();
  const timer = setInterval(() => { if (!document.hidden) refresh().catch(() => {}); }, REFRESH);
  app.onLeave(() => clearInterval(timer));
}

function activity(status, refresh) {
  if (!status.groups.length) {
    return [h("h1", {}, t("stock.no_groups")), h("p", {}, t("stock.no_groups_text")),
      h("div", { class: "buttons" }, h("a", { class: "button", href: "#/settings/groups" }, t("setup.groups")))];
  }
  const live = status.jobs.find((job) => job.name === "live");
  const running = status.jobs.some((job) => job.running);
  return [
    h("div", { class: "split" }, h("h1", {}, live.error ? t("stock.trouble") : running ? t("stock.working") : t("stock.up_to_date")),
      h("a", { href: "#/settings/jobs" }, t("stock.set_up_jobs"))),
    status.playbacks.length > 0 && h("p", {}, t("stock.playbacks", { sources: status.playbacks.join(", ") })),
    status.resting_connections > 0 && h("p", { class: "hint" }, t("stock.resting", { n: status.resting_connections })),
    h("ul", { class: "rows jobs" }, status.jobs.filter((job) => job.name !== "titles" || job.held !== "off").map((job) => jobRow(job, refresh))),
  ];
}

function jobRow(job, refresh) {
  const send = (action) => (self) => run(self, async () => {
    await api.post(`/jobs/${job.name}/${action}`);
    await new Promise((resolve) => setTimeout(resolve, 400));
    await refresh();
  });
  return h("li", {},
    h("strong", {}, JOBS[job.name]),
    h("div", { class: "state" }, job.running ? runningState(job) : idleState(job)),
    job.held !== "off" && h("div", { class: "actions" },
      !job.running && button(t("stock.start"), send("start"), "small quiet"),
      job.held === "paused" ? button(t("stock.resume"), send("resume"), "small quiet") : button(t("stock.pause"), send("pause"), "small quiet")));
}

function runningState(job) {
  return [
    h("p", {}, job.group ? t(`stock.phase.${job.phase}_in`, { group: job.group }) : t(`stock.phase.${job.phase || "start"}`)),
    job.total > 0 && progress(job.done / job.total),
    h("p", { class: "meta number" },
      job.total > 0 && h("span", {}, t("stock.progress", { done: job.done, total: job.total })),
      job.headers_per_second > 0 && job.group && h("span", {}, t("stock.speed", { speed: format.number(job.headers_per_second) })),
      job.name !== "titles" && h("span", {}, t("stock.connections", { n: job.connections }))),
  ];
}

function idleState(job) {
  if (job.held) {
    const until = ["paused", "window"].includes(job.held) && job.held_until > 0;
    return h("p", {}, t(`stock.held.${job.held}`), until && ` ${t("stock.until", { time: format.clock(job.held_until) })}`);
  }
  return [
    job.error && h("p", { class: "bad" }, job.error, job.failures > 1 && ` ${t("stock.attempts", { n: job.failures })}`),
    h("p", { class: "meta" }, job.last_run > 0 ? h("span", {}, t("stock.last_run", { age: format.age(job.last_run) })) : h("span", {}, t("stock.never_run")),
      job.next_run > 0 ? h("span", {}, t("stock.next_run", { time: format.until(job.next_run) })) : h("span", {}, t("stock.on_request"))),
  ];
}

function figures(stats) {
  const entries = [
    [t("stock.releases"), format.bigNumber(stats.releases)], [t("stock.volume"), format.size(stats.size)],
    [t("stock.headers_read"), format.bigNumber(stats.headers)], [t("stock.database"), format.size(stats.database_bytes), stats.limit_bytes > 0 && t("stock.limit", { size: format.size(stats.limit_bytes) })],
  ];
  if (stats.unchecked) entries.push([t("stock.unchecked"), format.bigNumber(stats.unchecked)]);
  if (stats.retries) entries.push([t("stock.retries"), format.bigNumber(stats.retries)]);
  if (stats.resolved) entries.push([t("stock.resolved"), format.bigNumber(stats.resolved)]);
  if (stats.titles) entries.push([t("stock.titles"), format.bigNumber(stats.titles)]);
  return h("dl", { class: "figures" }, entries.map(([name, value, note]) => h("div", {}, h("dt", {}, name), h("dd", {}, value), note && h("dd", { class: "hint" }, note))));
}

function groups(list, include) {
  if (!list.length) return null;
  return h("section", { class: "section" },
    h("div", { class: "split" }, h("h2", {}, t("settings.groups")), h("a", { href: "#/settings/groups" }, t("stock.change_groups"))),
    include.length > 0 && h("p", { class: "note" }, rich("stock.include", { terms: h("strong", {}, include.join(", ")) }), " ",
      h("a", { href: "#/settings/filter" }, t("stock.change"))),
    h("ul", { class: "rows" }, list.map((group) => h("li", {},
      h("strong", {}, group.name),
      group.error || group.backfill_error ? h("span", { class: "bad" }, group.error || group.backfill_error) : h("span", { class: "meta" }, reach(group),
        group.headers > 0 && h("span", {}, t("stock.headers", { count: format.bigNumber(group.headers) })),
        group.dropped > 0 && h("span", {}, t("stock.dropped", { share: format.percent(100 * group.dropped / group.headers) })))))));
}

function reach(group) {
  if (!group.enabled) return h("span", {}, t("stock.group_off"));
  if (!group.last_scan) return h("span", {}, t("stock.group_unread"));
  if (!group.oldest) return h("span", {}, t("stock.group_new"));
  return h("span", {}, t("stock.group_reach", { date: format.date(group.oldest) }));
}

function junk(stats) {
  const reasons = Object.entries(stats.junk_reasons);
  if (!reasons.length) return null;
  return h("section", { class: "section" },
    h("div", { class: "split" }, h("h2", {}, t("junk.title")), h("a", { href: "#/search?junk=true" }, t("stock.view_junk", { count: format.number(stats.junk) }))),
    h("p", { class: "hint" }, rich("stock.junk_text", { link: h("a", { href: "#/rejects" }, t("rejects.title")) })),
    h("ul", { class: "rows reasons-list" }, reasons.sort((a, b) => b[1] - a[1]).map(([reason, count]) =>
      h("li", {}, h("span", {}, format.reason(reason),
        stats.overruled[reason] > 0 && h("span", { class: "hint" }, ` ${t("stock.overruled", { count: format.number(stats.overruled[reason]) })}`)),
      h("span", { class: "number" }, format.number(count))))));
}
