import { api } from "../../api.js";
import { h, replace } from "../../dom.js";
import { button, field, form, run, toast, toggle, values } from "../../ui.js";
import { t } from "../../i18n.js";

export function providerForm(provider, submitLabel, onsubmit, ...extra) {
  const port = field({ label: t("provider.port"), name: "port", type: "number", min: "1", max: "65535", value: provider.port, required: true });
  const portInput = port.querySelector("input");
  const tls = toggle({
    label: t("provider.tls"), name: "tls", checked: provider.tls,
    onchange: ({ target }) => { // move the usual ports along, leave custom ones alone
      if (["563", "119"].includes(portInput.value)) portInput.value = target.checked ? "563" : "119";
    },
  });
  return form(submitLabel, onsubmit, [
    field({ label: t("provider.host"), name: "host", value: provider.host, placeholder: "news.example.org", autocapitalize: "none", spellcheck: "false", required: true }),
    pair(port, field({ label: t("jobs.connections"), name: "connections", type: "number", min: "1", max: "100", value: provider.connections, required: true, hint: t("provider.connections_hint") })),
    tls,
    field({ label: t("common.username"), name: "username", value: provider.username, autocomplete: "off", autocapitalize: "none" }),
    field({ label: t("common.password"), name: "password", type: "password", autocomplete: "new-password", placeholder: provider.has_password ? t("common.keep_secret") : "" }),
  ], ...extra);
}

function pair(...fields) {
  const row = document.createElement("div");
  row.className = "pair";
  row.append(...fields);
  return row;
}

export async function providerPanel() {
  const panel = h("div", { class: "stack" });
  const load = async () => {
    const { provider, checker } = await api.get("/settings");
    replace(panel, accessForm(provider, "/settings/provider"), checkerSection(checker, load));
  };
  await load();
  return panel;
}

function accessForm(access, path, saved, ...extra) {
  const test = button(t("provider.test"), (self) => run(self, async () => {
    await api.post(`${path}/test`, values(self.closest("form")));
    toast(t("provider.tested"));
  }), "quiet");
  return providerForm(access, t("common.save"), async (data) => {
    if (saved) await api.post(`${path}/test`, data); // a server that cannot look up articles would be of no use
    await api.put(path, data);
    toast(t("common.saved"));
    await saved?.();
  }, test, ...extra);
}

// checkerSection is about the optional second server, for example one that has more
// articles but no groups.
function checkerSection(checker, reload) {
  const remove = button(t("checker.remove"), (self) => run(self, async () => {
    await api.delete("/settings/checker");
    toast(t("common.saved"));
    await reload();
  }), "quiet");
  const used = Boolean(checker.host);
  return h("details", { class: "extra", open: used }, h("summary", {}, t("checker.title")),
    h("div", { class: "stack" }, h("p", { class: "hint" }, t("checker.text")),
      accessForm(checker, "/settings/checker", reload, used && remove)));
}
