import { api } from "../api.js";
import { h, replace } from "../dom.js";
import * as format from "../format.js";
import { button, confirmDialog, run, segments, toast } from "../ui.js";
import { t } from "../i18n.js";


const reasonList = (reasons) => h("ul", { class: "why" }, reasons.map(({ reason, detail }) =>
  h("li", {}, h("strong", {}, format.reason(reason)), detail && h("span", {}, detail))));

function databaseLinks(title) {
  if (!title) return null;
  const links = [
    title.imdb && ["IMDb", `https://www.imdb.com/title/${title.imdb}/`],
    title.tmdb && ["TMDB", `https://www.themoviedb.org/${title.series ? "tv" : "movie"}/${title.tmdb}`],
    title.tvdb && ["TheTVDB", `https://www.thetvdb.com/dereferrer/series/${title.tvdb}`],
    title.tvmaze && ["TVmaze", `https://www.tvmaze.com/shows/${title.tvmaze}`],
  ].filter(Boolean);
  return h("p", { class: "meta" }, links.map(([name, href]) => h("a", { href, target: "_blank", rel: "noreferrer" }, name)));
}

function episode({ season, episode: first, last_episode: last }) {
  if (first < 0) return t("release.season", { season });
  if (season < 0) return last > first ? t("release.counted_episodes", { first, last }) : t("release.counted_episode", { episode: first });
  return last > first ? t("release.episodes", { season, first, last }) : t("release.season_episode", { season, episode: first });
}

export async function showRelease(app, { rest: [guid = ""] }) {
  const release = await api.get(`/releases/${encodeURIComponent(guid)}`);
  if (!app.active()) return;
  const files = release.file_list;
  const expected = Math.max(release.files_total, files.length);
  const a = release.attributes;
  const facts = [
    release.title?.name && [release.title.series ? t("release.series") : t("release.movie"), [release.title.name, release.title.year && `(${release.title.year})`].filter(Boolean).join(" ")],
    (a.season >= 0 || a.episode >= 0) && [t("release.episode"), episode(a)],
    a.air_date && [t("release.air_date"), a.air_date.split("-").reverse().join(".")],
    [t("release.size"), format.size(release.size)],
    [t("release.posted"), format.dateTime(release.posted)],
    [t("release.category"), format.category(release.category)],
    [t("release.completion"), format.percent(release.completion)],
    [t("release.checked"), release.checked ? format.age(release.checked) : t("release.unchecked")],
    release.media?.seconds > 0 && [t("release.runtime"), format.duration(release.media.seconds)],
    release.media?.height > 0 && [t("release.picture"), `${release.media.width} × ${release.media.height}`],
    release.media?.audio?.length > 0 && [t("release.audio"), release.media.audio.map((track) => [track.language && format.language(track.language), track.codec].filter(Boolean).join(" ") || t("release.unknown")).join(", ")],
    a.group && [t("release.group"), h("a", { href: `#/search?release_group=${encodeURIComponent(a.group.toLowerCase())}` }, a.group)],
    [t("release.newsgroups", { n: release.groups.length }), release.groups.join(", "), "wide"],
    [t("release.poster"), release.poster, "wide"],
    release.normalized && release.normalized !== release.name && [t("release.normalized"), release.normalized, "wide"],
  ].filter(Boolean);
  const remove = async () => {
    if (!await confirmDialog(t("release.delete"), t("release.delete_text"), t("common.delete"))) return;
    await run(null, async () => {
      await api.delete(`/releases/${release.guid}`);
      toast(t("common.deleted"));
      history.back();
    });
  };

  const reload = () => showRelease(app, { rest: [guid] });
  const approve = (approved) => (self) => run(self, async () => {
    await api.put(`/releases/${release.guid}/approval`, { approved });
    toast(approved ? t("release.approved") : t("release.unapproved"));
    await reload();
  });
  const recheck = (self) => run(self, async () => {
    await api.post(`/releases/${release.guid}/check`);
    toast(t("release.recheck_queued"));
  });
  const admin = app.session.user.role === "admin";

  replace(app.view, h("article", { class: "stack" },
    h("h1", {}, release.name),
    h("p", { class: "tags" }, format.tags(a).join(" · ")),
    release.resolved_from && h("p", { class: "hint" }, t(`release.from.${release.resolved_from}`)),
    release.junk && h("div", { class: "note stack" }, h("p", {}, t("release.junk")), reasonList(release.junk),
      admin && h("div", { class: "buttons" }, button(t("release.approve"), approve(true), "quiet small"))),
    release.approved && h("div", { class: "note stack" }, h("p", {}, t("release.approved_text")),
      release.overruled && reasonList(release.overruled),
      admin && button(t("release.unapprove"), approve(false), "quiet small")),
    h("div", { class: "buttons" },
      h("a", { class: "button", href: `/api/v1/releases/${release.guid}/nzb` }, t("release.download")),
      admin && button(t("release.recheck"), recheck, "quiet"),
      admin && button(t("common.delete"), remove, "danger")),
    databaseLinks(release.title),
    h("dl", { class: "facts" }, facts.map(([name, value, width]) => h("div", { class: width }, h("dt", {}, name), h("dd", {}, value)))),
    h("section", { class: "section" },
      h("h2", {}, files.length === expected ? t("release.files", { n: files.length }) : t("release.files_found", { found: files.length, expected })),
      segments(files, expected),
      h("ul", { class: "rows filelist" }, files.map((file) => h("li", {},
        h("span", {}, file.name),
        h("span", { class: "hint number" }, format.size(file.size)),
        h("span", { class: `hint number ${file.parts < file.parts_total ? "bad" : ""}` }, t("release.parts", { parts: file.parts, total: file.parts_total })))))),
    release.contents.length > 0 && h("section", { class: "section" }, h("h2", {}, t("release.contents")),
      h("ul", { class: "rows filelist" }, release.contents.map((name) => h("li", {}, h("span", {}, name))))),
    release.nfo && h("section", { class: "section" }, h("h2", {}, "NFO"), h("pre", { class: "nfo" }, release.nfo)),
    release.alternatives.length > 0 && h("section", { class: "section" }, h("h2", {}, t("release.alternatives")),
      h("ul", { class: "rows" }, release.alternatives.map((other) => h("li", { class: "split" },
        h("a", { href: `#/release/${other.guid}` }, format.dateTime(other.posted)),
        h("span", { class: "meta" }, h("span", {}, format.size(other.size)), h("span", {}, t("release.complete", { share: format.percent(other.completion) })))))))));
}
