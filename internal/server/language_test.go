package server

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"newzdex/internal/fakes"
	"newzdex/internal/i18n"
	"newzdex/internal/store"
)

func (b *browser) speak(language string) *browser {
	b.header.Set("Accept-Language", language)
	return b
}

func TestAnswersInTheLanguageOfTheUser(t *testing.T) {
	f := start(t)
	f.check(f.store.AddGroup(store.GroupChoice{Name: "alt.binaries.test", BackfillDays: 7}))
	f.post(fakes.Upload("Debian Setup 1080p", []string{"debian.1080p.mkv.exe"}, 3, 0))
	f.check(f.store.Visited("alt.binaries.test", false, i18n.T("problem.no_group")))
	f.browser().api("POST", "/setup", credentials{"anna", password}, 200)

	for language, want := range map[string]struct{ login, unknown, category, group, reason string }{
		"de-DE,de;q=0.9,en;q=0.8": {"Benutzername oder Passwort stimmt nicht.", "Der Eintrag wurde nicht gefunden.", "Filme",
			"Diese Gruppe gibt es auf dem Newsserver nicht.", "Doppelte Endung: debian.1080p.mkv.exe"},
		"fr": {"User name or password is wrong.", "The entry was not found.", "Movies",
			"This group does not exist on the news server.", "Double extension: debian.1080p.mkv.exe"},
	} {
		b := f.browser().speak(language)
		if got := b.api("POST", "/login", credentials{"anna", "wrong"}, 400)["error"]; got != want.login {
			t.Errorf("%s: %q", language, got)
		}
		b.api("POST", "/login", credentials{"anna", password}, 200)
		if got := b.api("GET", "/releases/none", nil, 404)["error"]; got != want.unknown {
			t.Errorf("%s: %q", language, got)
		}
		_, raw := b.send("GET", "/api/v1/categories", nil)
		var categories []struct {
			ID   int
			Name string
		}
		if json.Unmarshal(raw, &categories); len(categories) != 8 || categories[1].ID != 2000 || categories[1].Name != want.category {
			t.Errorf("%s: %+v", language, categories)
		}
		_, raw = b.send("GET", "/api/v1/groups", nil)
		var groups []store.Group
		if json.Unmarshal(raw, &groups); len(groups) != 1 || groups[0].Error.String() != want.group {
			t.Errorf("%s: %s", language, raw)
		}
		if _, raw = b.send("GET", "/api/v1/releases?junk=true", nil); !strings.Contains(string(raw), want.reason) {
			t.Errorf("%s: %q is missing in %s", language, want.reason, raw)
		}
		if _, raw = b.send("GET", "/api/v1/status", nil); !strings.Contains(string(raw), want.group) {
			t.Errorf("%s: %q is missing in %s", language, want.group, raw)
		}
	}
}

func TestEveryRouteIsDescribed(t *testing.T) {
	f := start(t)
	descriptions := map[string][]string{}
	for _, language := range i18n.Languages() {
		_, raw := f.browser().speak(language).send("GET", "/api/v1/openapi.json", nil)
		var document struct {
			Paths map[string]map[string]struct {
				Summary, Description string
				Tags                 []string
				Parameters           []struct{ In, Description string }
			}
		}
		if err := json.Unmarshal(raw, &document); err != nil || len(document.Paths) < 30 {
			t.Fatal(err, len(document.Paths))
		}
		for path, methods := range document.Paths {
			for method, operation := range methods {
				texts := append([]string{operation.Summary, operation.Description}, operation.Tags...)
				for _, p := range operation.Parameters {
					if p.In == "query" {
						texts = append(texts, p.Description)
					}
				}
				if slices.ContainsFunc(texts, func(text string) bool { return text == "" || strings.HasPrefix(text, "api.") }) {
					t.Errorf("%s: %s %s: %q", language, method, path, texts)
				}
				descriptions[language] = append(descriptions[language], operation.Summary)
			}
		}
		slices.Sort(descriptions[language])
	}
	if slices.Equal(descriptions["de"], descriptions["en"]) {
		t.Error("both languages have the same text")
	}
}
