import { api } from "../../api.js";
import { h, replace } from "../../dom.js";
import * as format from "../../format.js";
import { button, confirmDialog, field, promptDialog, run, toast } from "../../ui.js";
import { t } from "../../i18n.js";

const ROLES = [["user", t("role.user")], ["admin", t("role.admin")]];
const passwordField = () => field({ label: t("common.password"), name: "password", type: "password", autocomplete: "new-password", minlength: "8", required: true, hint: t("users.password_hint") });

export async function usersPanel(app) {
  const list = h("ul", { class: "rows" });
  const reload = async () => replace(list, (await api.get("/users")).map((user) => userRow(user, app.session.user, reload)));
  await reload();
  const create = () => promptDialog(t("users.create"), [
    field({ label: t("common.username"), name: "name", autocomplete: "off", autocapitalize: "none", required: true }),
    passwordField(),
    field({ label: t("users.role"), name: "role", options: ROLES, value: "user" }),
  ], t("users.create_submit"), async (data) => {
    await api.post("/users", data);
    toast(`${data.name} angelegt`);
    await reload();
  });
  return [h("div", { class: "buttons" }, button(t("users.create"), create)), list];
}

function userRow(user, me, reload) {
  const update = (change) => run(null, async () => {
    try {
      await api.put(`/users/${user.id}`, { role: user.role, disabled: user.disabled, ...change });
      toast(t("common.saved"));
    } finally {
      await reload();
    }
  });
  const role = h("select", { "aria-label": t("users.role_of", { name: user.name }), onchange: ({ target }) => update({ role: target.value }) },
    ROLES.map(([value, label]) => h("option", { value }, label)));
  role.value = user.role;
  const remove = async () => {
    if (!await confirmDialog(t("users.delete", { name: user.name }), t("users.delete_text"), t("common.delete"))) return;
    await run(null, async () => { await api.delete(`/users/${user.id}`); toast(t("common.deleted")); await reload(); });
  };
  const password = () => promptDialog(t("users.password_for", { name: user.name }), [passwordField()], t("common.save"), async (data) => {
    await api.put(`/users/${user.id}/password`, data);
    toast(t("account.password_saved"));
  });
  const self = user.id === me.id;
  return h("li", {}, h("div", { class: "split" },
    h("div", {}, h("strong", {}, user.name, self && " (du)"),
      h("p", { class: "meta" }, user.disabled && h("span", { class: "bad" }, t("users.disabled")), user.has_oidc && h("span", {}, "OIDC"),
        user.email && h("span", {}, user.email), h("span", {}, user.last_login ? t("users.last_login", { age: format.age(user.last_login) }) : t("users.no_login")))),
    !self && h("div", { class: "actions" }, role,
      button(user.disabled ? t("users.enable") : t("users.disable"), () => update({ disabled: !user.disabled }), "small quiet"),
      button(t("common.password"), password, "small quiet"), button(t("common.delete"), remove, "small quiet"))));
}
