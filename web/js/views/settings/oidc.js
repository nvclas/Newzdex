import { api } from "../../api.js";
import { h } from "../../dom.js";
import { button, copyField, field, form, run, toast, toggle, values } from "../../ui.js";
import { t } from "../../i18n.js";

export async function oidcPanel(app) {
  const { oidc } = await api.get("/settings");
  const abilities = h("p", { class: "note", role: "status", hidden: true });
  const test = button(t("oidc.test"), (self) => run(self, async () => {
    abilities.hidden = true;
    const can = await api.post("/settings/oidc/test", values(self.closest("form")));
    abilities.textContent = t(`oidc.can.${can.logout && can.backchannel_logout ? "both" : can.logout ? "logout" : can.backchannel_logout ? "backchannel" : "neither"}`);
    abilities.hidden = false;
  }), "quiet");
  return [
    h("p", {}, t("oidc.text")),
    copyField(t("oidc.redirect"), oidc.redirect_url),
    form(t("common.save"), async (data) => {
      await api.put("/settings/oidc", data);
      await app.refreshSession();
      toast(t("common.saved"));
    }, [
      toggle({ label: t("oidc.enabled"), name: "enabled", checked: oidc.enabled }),
      field({ label: t("oidc.name"), name: "name", value: oidc.name, required: true, maxlength: "40" }),
      field({ label: t("oidc.issuer"), name: "issuer", type: "url", value: oidc.issuer, placeholder: "https://auth.example.org", hint: t("oidc.issuer_hint") }),
      field({ label: t("oidc.client_id"), name: "client_id", value: oidc.client_id, autocapitalize: "none", spellcheck: "false" }),
      field({ label: t("oidc.client_secret"), name: "client_secret", type: "password", autocomplete: "new-password", placeholder: oidc.has_secret ? t("common.keep_secret") : "" }),
      field({ label: t("oidc.scopes"), name: "scopes", value: oidc.scopes }),
      h("h2", {}, t("oidc.who")),
      toggle({ label: t("oidc.create"), name: "create_users", checked: oidc.create_users, hint: t("oidc.create_hint") }),
      toggle({ label: t("oidc.link"), name: "link_users", checked: oidc.link_users, hint: t("oidc.link_hint") }),
      field({ label: t("oidc.claim"), name: "groups_claim", value: oidc.groups_claim }),
      field({ label: t("oidc.allowed"), name: "allowed_groups", type: "lines", value: oidc.allowed_groups, hint: t("oidc.allowed_hint") }),
      field({ label: t("oidc.admins"), name: "admin_groups", type: "lines", value: oidc.admin_groups, hint: t("oidc.admins_hint") }),
      h("h2", {}, t("oidc.sign_out")),
      toggle({ label: t("oidc.logout"), name: "logout", checked: oidc.logout, hint: t("oidc.logout_hint") }),
      copyField(t("oidc.logout_url"), oidc.logout_url),
      toggle({ label: t("oidc.backchannel"), name: "backchannel_logout", checked: oidc.backchannel_logout, hint: t("oidc.backchannel_hint") }),
      copyField(t("oidc.backchannel_url"), oidc.backchannel_url),
      h("p", { class: "hint" }, t("oidc.urls_hint")),
      h("h2", {}, t("oidc.page")),
      toggle({ label: t("oidc.auto"), name: "auto_login", checked: oidc.auto_login, hint: t("oidc.auto_hint", { address: `${location.origin}/#/login?password=1` }) }),
      toggle({ label: t("oidc.password"), name: "password_login", checked: oidc.password_login, hint: t("oidc.password_hint") }),
      abilities,
    ], test),
  ];
}
