import { api } from "../api.js";
import { h, replace } from "../dom.js";
import * as format from "../format.js";
import { button, confirmDialog, copyField, field, form, languagePicker, run, toast, toggle } from "../ui.js";
import { rich, t } from "../i18n.js";

export async function showAccount(app) {
  const [user, keys] = await Promise.all([api.get("/account"), api.get("/account/keys")]);
  if (!app.active()) return;
  const reload = () => showAccount(app);
  const signOut = (self) => run(self, async () => {
    const answer = await api.post("/logout");
    if (answer?.redirect) { // on to the provider, which sends the browser back afterwards
      location.assign(answer.redirect);
      return;
    }
    await app.refreshSession();
    app.go("#/login?stay=1");
  });
  replace(app.view,
    h("div", { class: "split" },
      h("div", {}, h("h1", {}, user.name), h("p", { class: "hint" }, user.role === "admin" ? t("role.admin") : t("role.user"))),
      button(t("account.sign_out"), signOut, "quiet")),
    keySection(keys, user, reload),
    passwordSection(user, reload),
    ssoSection(app.session, user, reload),
    h("section", { class: "section" }, h("h2", {}, t("language.title")), languagePicker(), h("p", { class: "hint" }, t("language.hint"))));
}

function keySection(keys, user, reload) {
  const created = h("div");
  const create = async ({ name, manage = false }, target) => {
    const { key } = await api.post("/account/keys", { name, manage });
    target.reset();
    replace(created, newKey(name, key));
    replace(list, keyRows(await api.get("/account/keys"), reload));
  };
  const list = h("ul", { class: "rows" }, keyRows(keys, reload));
  return h("section", { class: "section" },
    h("h2", {}, t("account.keys")),
    h("p", {}, rich("account.keys_text", { link: h("a", { href: "#/api" }, t("account.keys_link")) })),
    form(t("account.key_create"), create, [
      field({ label: t("common.name"), name: "name", placeholder: "Prowlarr", maxlength: "64", required: true }),
      user.role === "admin" && toggle({ label: t("account.key_manage"), name: "manage", hint: t("account.key_manage_hint") }),
    ]),
    created, list);
}

function newKey(name, key) {
  const address = `${location.origin}/api`;
  return h("div", { class: "note stack" },
    h("h3", {}, t("account.key_for", { name })),
    h("p", {}, t("account.key_once")),
    copyField(t("account.key"), key),
    copyField(t("account.key_address"), address),
    h("p", { class: "hint" }, t("account.key_newznab")),
    copyField(t("account.key_rss"), `${address}?t=search&apikey=${key}`));
}

function keyRows(keys, reload) {
  if (!keys.length) return h("li", { class: "hint" }, t("account.key_none"));
  return keys.map((key) => h("li", {}, h("div", { class: "split" },
    h("div", {}, h("strong", {}, key.name),
      h("p", { class: "meta" }, h("code", {}, `${key.hint}…`), key.manage && h("span", {}, t("account.key_manages")),
        h("span", {}, key.last_used ? t("account.key_used", { age: format.age(key.last_used) }) : t("account.key_unused")))),
    button(t("common.delete"), async () => {
      if (!await confirmDialog(t("account.key_delete", { name: key.name }), t("account.key_delete_text"), t("common.delete"))) return;
      await run(null, async () => { await api.delete(`/account/keys/${key.id}`); toast(t("common.deleted")); await reload(); });
    }, "quiet small"))));
}

function passwordSection(user, reload) {
  return h("section", { class: "section" },
    h("h2", {}, user.has_password ? t("account.password_change") : t("account.password_set")),
    form(t("account.password_save"), async ({ old = "", password }) => {
      await api.put("/account/password", { old, password });
      toast(t("account.password_saved"));
      await reload();
    }, [
      user.has_password && field({ label: t("account.password_old"), name: "old", type: "password", autocomplete: "current-password", required: true }),
      field({ label: t("account.password_new"), name: "password", type: "password", autocomplete: "new-password", minlength: "8", required: true, hint: t("account.password_hint") }),
    ]));
}

function ssoSection(session, user, reload) {
  if (!session.sso && !user.has_oidc) return null;
  const unlink = (self) => run(self, async () => { await api.delete("/account/oidc"); toast(t("account.sso_unlinked")); await reload(); });
  return h("section", { class: "section" },
    h("h2", {}, session.sso || "OIDC"),
    user.has_oidc
      ? [h("p", {}, t("account.sso_linked")), h("div", { class: "buttons" }, button(t("account.sso_unlink"), unlink, "quiet"))]
      : [h("p", {}, t("account.sso_link_text")),
        h("div", { class: "buttons" }, h("a", { class: "button", href: "/auth/oidc/start?link=1" }, t("account.sso_link")))]);
}
