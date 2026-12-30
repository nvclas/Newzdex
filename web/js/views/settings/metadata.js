import { api } from "../../api.js";
import { h } from "../../dom.js";
import { button, field, form, run, toast, toggle, values } from "../../ui.js";
import { rich, t } from "../../i18n.js";

export async function metadataPanel() {
  const { metadata } = await api.get("/settings");
  const test = button(t("provider.test"), (self) => run(self, async () => {
    await api.post("/settings/metadata/test", values(self.closest("form")));
    toast(t("metadata.tested"));
  }), "quiet");
  return [
    h("p", {}, t("metadata.text")),
    form(t("common.save"), async (data) => {
      await api.put("/settings/metadata", data);
      toast(t("common.saved"));
    }, [
      toggle({ label: t("metadata.enabled"), name: "enabled", checked: metadata.enabled, hint: t("metadata.enabled_hint") }),
      field({ label: t("metadata.key"), name: "tmdb_key", type: "password", autocomplete: "off", placeholder: metadata.has_tmdb_key ? t("common.keep_secret") : "", hint: t("metadata.key_hint") }),
    ], test),
    h("p", { class: "hint" }, rich("metadata.credits", { link: h("a", { href: "https://www.tvmaze.com", target: "_blank", rel: "noreferrer" }, "TVmaze") }),
      // TMDB asks for exactly this sentence
      " This product uses the TMDB API but is not endorsed or certified by TMDB."),
  ];
}
