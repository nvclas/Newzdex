import { api } from "../../api.js";
import { size } from "../../format.js";
import { field, form, toast } from "../../ui.js";
import { t } from "../../i18n.js";

export async function generalPanel(app) {
  const [{ general }, { stats }] = await Promise.all([api.get("/settings"), api.get("/status")]);
  return form(t("common.save"), async (data) => {
    await api.put("/settings/general", data);
    await app.refreshSession();
    toast(t("common.saved"));
  }, [
    field({ label: t("common.name"), name: "title", value: general.title, required: true, maxlength: "60" }),
    field({ label: t("general.public_url"), name: "public_url", type: "url", value: general.public_url, placeholder: "https://indexer.example.org", hint: t("general.public_url_hint") }),
    field({ label: t("general.max_size"), name: "max_index_gb", type: "number", min: "0", step: "any", value: general.max_index_gb, hint: t("general.max_size_hint", { size: size(stats.database_bytes) }) }),
    field({ label: t("general.retention"), name: "retention_days", type: "number", min: "0", value: general.retention_days, hint: t("general.retention_hint") }),
    field({ label: t("general.requests"), name: "requests_per_minute", type: "number", min: "0", value: general.requests_per_minute, hint: t("general.requests_hint") }),
  ]);
}
