// Entry point: load the session, draw the menu, show pages according to the address
import { api } from "./api.js";
import { h, icon, replace } from "./dom.js";
import { loading } from "./ui.js";
import { showAccount } from "./views/account.js";
import { showApi } from "./views/apidocs.js";
import { showLogin } from "./views/login.js";
import { showRejects } from "./views/rejects.js";
import { showRelease } from "./views/release.js";
import { showSearch } from "./views/search.js";
import { showSettings } from "./views/settings.js";
import { showSetup } from "./views/setup.js";
import { showStock } from "./views/stock.js";
import { t } from "./i18n.js";

const VIEWS = {
  search: { show: showSearch },
  release: { show: showRelease, menu: "search" },
  stock: { show: showStock, admin: true },
  rejects: { show: showRejects, admin: true, menu: "stock" },
  settings: { show: showSettings, admin: true },
  setup: { show: showSetup, admin: true, menu: "settings" },
  account: { show: showAccount },
  api: { show: showApi, menu: "account" },
};

const MENU = [
  { name: "search", label: t("nav.search") },
  { name: "stock", label: t("nav.stock"), admin: true },
  { name: "settings", label: t("nav.settings"), admin: true },
  { name: "account", label: t("nav.account") },
];

const app = {
  session: null,
  view: document.getElementById("view"),
  masthead: document.getElementById("masthead"),

  // Pages register here what has to be stopped when leaving them
  onLeave(action) { cleanups.push(action); },
  async refreshSession() { app.session = await api.get("/session"); },
  go(target) {
    if (location.hash === target) render();
    else location.hash = target;
  },
};
let cleanups = [];
let current = 0;

function parseHash() {
  const [path, query = ""] = location.hash.replace(/^#\/?/, "").split("?");
  const [name, ...rest] = path.split("/");
  return { name: name || "search", rest: rest.map(decodeURIComponent), params: new URLSearchParams(query) };
}

function drawChrome(active, band) {
  const { user, title } = app.session;
  document.title = title;
  const items = user ? MENU.filter((item) => !item.admin || user.role === "admin") : [];
  const link = (item, withIcon) => h("a", { href: `#/${item.name}`, "aria-current": item.name === active && "page" },
    withIcon && icon(item.name), item.label);
  replace(app.masthead,
    h("div", { class: "bar" },
      h("a", { class: "brand", href: "#/" }, h("img", { src: "/icon.svg", alt: "" }), title),
      h("div", { class: "links" }, items.map((item) => link(item, false)))),
    band);
  const tabs = document.getElementById("tabs");
  tabs.setAttribute("aria-label", t("nav.main"));
  replace(tabs, items.map((item) => link(item, true)));
}

async function render() {
  cleanups.forEach((action) => action());
  cleanups = [];
  const turn = ++current;
  if (!app.session) await app.refreshSession();
  if (turn !== current) return;

  const route = parseHash();
  const { user, setup } = app.session;
  if (!user) {
    drawChrome();
    return setup ? showSetup(app, route) : showLogin(app, route);
  }
  let view = VIEWS[route.name] ?? VIEWS.search;
  if (view.admin && user.role !== "admin") view = VIEWS.search;
  const name = Object.keys(VIEWS).find((key) => VIEWS[key] === view);
  drawChrome(view.menu ?? name);
  loading(app.view);
  try {
    await view.show({ ...app, session: app.session, active: () => turn === current }, route);
  } catch (error) {
    if (turn === current && error.status !== 401) replace(app.view, h("p", { class: "note bad" }, error.message));
  }
}

addEventListener("hashchange", () => {
  scrollTo(0, 0);
  render().then(() => app.view.focus({ preventScroll: true }));
});
addEventListener("signed-out", () => {
  if (!app.session?.user) return;
  app.session = null;
  render();
});
render().catch((error) => replace(app.view, h("p", { class: "note bad" }, error.message)));
