import { api } from "../api.js";
import { h, replace } from "../dom.js";
import { rich, t } from "../i18n.js";

// Overview of both APIs. The list comes from the OpenAPI document of the server.
export async function showApi(app) {
  const document = await api.get("/openapi.json");
  if (!app.active()) return;
  const groups = {};
  for (const [path, methods] of Object.entries(document.paths)) {
    for (const [method, operation] of Object.entries(methods)) {
      (groups[operation.tags[0]] ??= []).push({ path, method: method.toUpperCase(), ...operation });
    }
  }
  const base = document.servers[0].url;
  const key = t("apidocs.your_key");
  replace(app.view, h("div", { class: "stack" },
    h("h1", {}, "API"),
    h("section", { class: "section" }, h("h2", {}, "Newznab"),
      h("p", {}, rich("apidocs.newznab", { option: h("code", {}, "o=json") })),
      h("pre", {}, [
        `${location.origin}/api?t=caps`,
        `${location.origin}/api?t=search&q=debian&cat=4000&apikey=${key}`,
        `${location.origin}/api?t=tvsearch&q=show&season=1&ep=3&apikey=${key}`,
        `${location.origin}/api?t=movie&imdbid=tt1254207&apikey=${key}`,
        `${location.origin}/api?t=get&id=GUID&apikey=${key}`,
      ].join("\n")),
      h("p", { class: "hint" }, t("apidocs.newznab_more"))),
    h("section", { class: "section" }, h("h2", {}, "JSON"),
      h("p", {}, rich("apidocs.json", { link: h("a", { href: "/api/v1/openapi.json" }, "OpenAPI") })),
      h("pre", {}, `curl -H "Authorization: Bearer ${key}" "${base}/releases?q=debian"`)),
    Object.entries(groups).map(([name, operations]) => h("section", { class: "section" }, h("h3", {}, name),
      h("ul", { class: "rows" }, operations.map(endpoint))))));
}

function endpoint(operation) {
  const inputs = operation.parameters.filter((parameter) => parameter.in === "query")
    .map((parameter) => [parameter.name, parameter.description]);
  const body = operation.requestBody?.content["application/json"].schema.properties ?? {};
  inputs.push(...Object.entries(body).map(([name, schema]) => [name, schema.type]));
  return h("li", { class: "endpoint" }, h("b", {}, operation.method),
    h("div", {}, h("code", {}, operation.path), h("p", {}, operation.summary), h("p", { class: "hint" }, operation.description),
      inputs.length > 0 && h("details", {}, h("summary", {}, t("apidocs.fields")),
        h("ul", {}, inputs.map(([name, text]) => h("li", {}, h("code", {}, name), " ", h("span", { class: "hint" }, text)))))));
}
