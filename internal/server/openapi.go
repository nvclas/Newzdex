package server

import (
	"reflect"
	"regexp"
	"strings"

	"newzdex/internal/i18n"
)

var pathParameter = regexp.MustCompile(`\{(\w+)\}`)

var accessNotes = map[access]string{
	forEveryone: "api.access.everyone", forSearch: "api.access.search", forHooks: "api.access.hooks",
	forAccount: "api.access.account", forAdmins: "api.access.admins",
}

// getOpenAPI derives the description of the API from the list of routes.
func (s *Server) getOpenAPI(r *request) (any, error) {
	type object = map[string]any
	say := func(key string) string { return i18n.T(key).In(language(r.Request)) }
	paths := object{}
	for _, route := range s.routes() {
		parameters := []object{}
		for _, match := range pathParameter.FindAllStringSubmatch(route.path, -1) {
			parameters = append(parameters, object{"name": match[1], "in": "path", "required": true, "schema": object{"type": "string"}})
		}
		for _, p := range route.query {
			parameters = append(parameters, object{"name": p.name, "in": "query", "description": say("api.param." + p.about), "schema": object{"type": p.kind}})
		}
		operation := object{
			"tags": []string{say("api.tag." + route.group)}, "summary": say("api." + route.method + " " + route.path),
			"description": say(accessNotes[route.access]),
			"parameters":  parameters,
			"responses": object{
				"200":     object{"description": say("api.ok")},
				"default": object{"description": say("api.failed"), "content": jsonContent(schemaOf(reflect.TypeFor[struct{ Error string }]()))},
			},
		}
		if route.body != nil {
			operation["requestBody"] = object{"required": true, "content": jsonContent(schemaOf(reflect.TypeOf(route.body)))}
		}
		if route.access == forEveryone {
			operation["security"] = []object{}
		}
		methods, ok := paths[route.path].(object)
		if !ok {
			methods = object{}
			paths[route.path] = methods
		}
		methods[strings.ToLower(route.method)] = operation
	}
	return object{
		"openapi": "3.1.0",
		"info": object{"title": s.store.Settings().General.Title, "version": "1",
			"description": say("api.about")},
		"servers":  []object{{"url": s.baseURL(r.Request) + "/api/v1"}},
		"security": []object{{"bearer": []string{}}, {"header": []string{}}},
		"components": object{"securitySchemes": object{
			"bearer": object{"type": "http", "scheme": "bearer"},
			"header": object{"type": "apiKey", "in": "header", "name": "X-Api-Key"},
		}},
		"paths": paths,
	}, nil
}

func jsonContent(schema any) map[string]any {
	return map[string]any{"application/json": map[string]any{"schema": schema}}
}

func schemaOf(t reflect.Type) map[string]any {
	if t == reflect.TypeFor[i18n.Text]() {
		return map[string]any{"type": "string"}
	}
	switch t.Kind() {
	case reflect.Struct:
		properties := map[string]any{}
		for i := range t.NumField() {
			field := t.Field(i)
			name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
			if !field.IsExported() || name == "-" {
				continue
			}
			if name == "" {
				name = strings.ToLower(field.Name)
			}
			properties[name] = schemaOf(field.Type)
		}
		return map[string]any{"type": "object", "properties": properties}
	case reflect.Pointer:
		return schemaOf(t.Elem())
	case reflect.Slice:
		return map[string]any{"type": "array", "items": schemaOf(t.Elem())}
	case reflect.Bool:
		return map[string]any{"type": "boolean"}
	case reflect.Int, reflect.Int64:
		return map[string]any{"type": "integer"}
	case reflect.Float64:
		return map[string]any{"type": "number"}
	}
	return map[string]any{"type": "string"}
}
