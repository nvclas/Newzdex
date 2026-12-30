import { h, replace } from "../dom.js";
import { filterPanel } from "./settings/filter.js";
import { generalPanel } from "./settings/general.js";
import { groupManager } from "./settings/groups.js";
import { jobsPanel } from "./settings/jobs.js";
import { metadataPanel } from "./settings/metadata.js";
import { oidcPanel } from "./settings/oidc.js";
import { providerPanel } from "./settings/provider.js";
import { usersPanel } from "./settings/users.js";
import { t } from "../i18n.js";

const PANELS = {
  provider: [t("settings.provider"), providerPanel],
  groups: [t("settings.groups"), groupManager],
  jobs: [t("settings.jobs"), jobsPanel],
  filter: [t("settings.filter"), filterPanel],
  metadata: [t("settings.metadata"), metadataPanel],
  oidc: [t("settings.oidc"), oidcPanel],
  users: [t("settings.users"), usersPanel],
  general: [t("settings.general"), generalPanel],
};

export async function showSettings(app, { rest: [name] }) {
  if (!PANELS[name]) name = "provider";
  const [title, build] = PANELS[name];
  const content = await build(app);
  if (!app.active()) return;
  const links = Object.entries(PANELS).map(([key, [label]]) =>
    h("a", { href: `#/settings/${key}`, "aria-current": key === name && "page" }, label));
  replace(app.view, h("h1", {}, t("nav.settings")),
    h("div", { class: "settings" }, h("nav", { "aria-label": t("nav.settings") }, links),
      h("section", { class: "panel", "aria-label": title }, content)));
  // offsetLeft instead of scrollIntoView: the page itself should stay where it is
  const active = links.find((link) => link.hasAttribute("aria-current"));
  active.parentElement.scrollLeft = active.offsetLeft - 24;
}
