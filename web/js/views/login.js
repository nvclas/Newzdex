import { api } from "../api.js";
import { h, replace } from "../dom.js";
import { field, form, languagePicker } from "../ui.js";
import { t } from "../i18n.js";

// After a failed OIDC sign-in the server only sends a code.
const ERRORS = {
  disabled: t("login.error.disabled"),
  unreachable: t("login.error.unreachable"),
  expired: t("login.error.expired"),
  denied: t("login.error.denied"),
  failed: t("login.error.failed"),
  not_allowed: t("login.error.not_allowed"),
  no_account: t("login.error.no_account"),
  taken: t("login.error.taken"),
  blocked: t("login.error.blocked"),
  exists: t("login.error.exists"), // and a second account would be possible
  exists_only: t("login.error.exists"),
};

// Goes straight to the provider, except after a problem or after signing out. If the
// provider sends someone back without a session, a second attempt would not help.
function skipPage(session, params) {
  if (!session.auto_login || ["error", "signed_out", "stay", "password"].some((name) => params.has(name))) return false;
  try {
    if (Date.now() - Number(sessionStorage.getItem("provider")) < 20_000) return false;
    sessionStorage.setItem("provider", String(Date.now()));
  } catch { return false; }
  location.replace("/auth/oidc/start");
  return true;
}

export function showLogin(app, { params }) {
  const { session } = app;
  if (skipPage(session, params)) return;
  const error = ERRORS[params.get("error")];
  const namesake = error === ERRORS.exists;
  const submit = async (data) => {
    await api.post("/login", data);
    if (namesake) { // the password has proven that both accounts belong together
      location.assign("/auth/oidc/start?link=1");
      return;
    }
    await app.refreshSession();
    app.go("#/search");
  };
  replace(app.view, h("div", { class: "gate" },
    h("h1", {}, t("login.sign_in")),
    error && h("p", { class: namesake ? "note" : "note bad" }, error),
    params.has("signed_out") && h("p", { class: "note" }, t("login.signed_out")),
    session.sso && !namesake && h("a", { class: "button", href: "/auth/oidc/start" }, t("login.sso", { name: session.sso })),
    session.sso && !namesake && session.password_login && h("p", { class: "divider" }, t("login.or_password")),
    session.password_login && form(namesake ? t("login.sign_in_and_link") : t("login.sign_in"), submit, [
      field({ label: t("common.username"), name: "name", autocomplete: "username", autocapitalize: "none", required: true }),
      field({ label: t("common.password"), name: "password", type: "password", autocomplete: "current-password", required: true }),
    ]),
    params.get("error") === "exists" && h("a", { href: "/auth/oidc/start?separate=1" }, t("login.separate")),
    languagePicker()));
}
