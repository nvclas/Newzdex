import { api } from "../api.js";
import { h, replace } from "../dom.js";
import { button, field, form, languagePicker } from "../ui.js";
import { groupManager } from "./settings/groups.js";
import { providerForm } from "./settings/provider.js";
import { t } from "../i18n.js";

const STEPS = [t("nav.account"), t("settings.provider"), t("settings.groups")];

// Guided setup: first account, news server, groups.
export async function showSetup(app) {
  if (app.session.setup) return accountStep(app);
  const settings = await api.get("/settings");
  return app.session.configured ? groupStep(app) : providerStep(app, settings.provider);
}

function draw(app, step, title, text, ...content) {
  replace(app.view, h("div", { class: "gate wide" },
    h("ol", { class: "steps" }, STEPS.map((name, i) =>
      h("li", { class: i < step ? "done" : "", "aria-current": i === step && "step" }, name))),
    h("h1", {}, title), h("p", {}, text), content));
}

function accountStep(app) {
  draw(app, 0, t("setup.welcome"), t("setup.welcome_text"),
    form(t("users.create"), async ({ name, password }) => {
      await api.post("/setup", { name, password });
      await app.refreshSession();
      app.go("#/setup");
    }, [
      field({ label: t("common.username"), name: "name", autocomplete: "username", autocapitalize: "none", required: true }),
      field({ label: t("common.password"), name: "password", type: "password", autocomplete: "new-password", minlength: "8", required: true, hint: t("users.password_hint") }),
    ]),
    languagePicker());
}

function providerStep(app, provider) {
  draw(app, 1, t("setup.provider"), t("setup.provider_text"),
    providerForm(provider, t("setup.connect"), async (data) => {
      await api.post("/settings/provider/test", data);
      await api.put("/settings/provider", data);
      await app.refreshSession();
      groupStep(app);
    }));
}

async function groupStep(app) {
  const manager = await groupManager(app);
  draw(app, 2, t("setup.groups"), t("setup.groups_text"),
    manager, h("div", { class: "buttons" }, button(t("setup.done"), () => app.go("#/stock"))));
}
