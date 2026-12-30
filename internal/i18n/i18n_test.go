package i18n

import (
	"encoding/json"
	"io/fs"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"newzdex/web"
)

func placeholders(s string) []string {
	return slices.Compact(slices.Sorted(slices.Values(placeholder.FindAllString(s, -1))))
}

func TestLanguagesMatch(t *testing.T) {
	if got := Languages(); !slices.Equal(got, []string{"de", "en"}) {
		t.Fatal(got)
	}
	for language, entries := range texts {
		for key, reference := range texts[Fallback] {
			got, ok := entries[key]
			if !ok || got.one == "" || got.other == "" {
				t.Errorf("%s: %q is missing", language, key)
				continue
			}
			if !slices.Equal(placeholders(got.other), placeholders(reference.other)) {
				t.Errorf("%s: %q has other placeholders: %q", language, key, got.other)
			}
			for _, name := range placeholders(got.one) { // "1 part" may leave out {n}
				if !slices.Contains(placeholders(got.other), name) {
					t.Errorf("%s: %q has %s only in the singular", language, key, name)
				}
			}
			if (got.one != got.other) != (reference.one != reference.other) && !strings.Contains(got.other+reference.other, "Newsgroup") {
				t.Errorf("%s: %q has singular and plural in only one language", language, key)
			}
		}
		if len(entries) != len(texts[Fallback]) {
			t.Errorf("%s has %d texts instead of %d", language, len(entries), len(texts[Fallback]))
		}
	}
}

// Every key in the program needs a text, and every text has to be used somewhere.
func TestKeysAreUsed(t *testing.T) {
	var source strings.Builder
	read := func(files fs.FS, wanted string) {
		fs.WalkDir(files, ".", func(path string, entry fs.DirEntry, err error) error {
			if err == nil && !entry.IsDir() && strings.HasSuffix(path, wanted) && !strings.HasSuffix(path, "_test.go") {
				raw, _ := fs.ReadFile(files, path)
				source.Write(raw)
			}
			return nil
		})
	}
	read(web.Files, ".js")
	script := source.String()
	read(os.DirFS("../.."), ".go")
	program := source.String()

	used := map[string]bool{}
	for _, m := range regexp.MustCompile(`\b(?:t|rich)\("([\w.]+)"`).FindAllStringSubmatch(script, -1) {
		used[m[1]] = true
	}
	for _, m := range regexp.MustCompile(`"((?:error|problem|why|time|api)\.\w[\w.]*)"`).FindAllStringSubmatch(program, -1) {
		if !strings.HasSuffix(m[1], ".") {
			used[m[1]] = true
		}
	}
	for key := range used {
		if _, ok := texts[Fallback][key]; !ok {
			t.Errorf("%q has no text", key)
		}
	}
	// `reason.${name}` and "category." + id
	var prefixes []string
	for _, m := range regexp.MustCompile("[`\"]([a-z_]+\\.(?:[a-z_]+\\.)*)(?:\\$\\{|\" ?\\+)").FindAllStringSubmatch(program, -1) {
		prefixes = append(prefixes, m[1])
	}
	for key := range maps.Keys(texts[Fallback]) {
		if !used[key] && !slices.ContainsFunc(prefixes, func(prefix string) bool { return strings.HasPrefix(key, prefix) }) {
			t.Errorf("%q is not used", key)
		}
	}
}

func TestMessages(t *testing.T) {
	short := T("why.short", "actual", T("time.seconds", "n", 1), "stated", T("time.minutes", "n", 90))
	for _, c := range []struct {
		message Message
		en, de  string
	}{
		{T("why.incomplete", "share", 89.125, "wanted", 95.0), "89.13% present, 95% required", "89,13 % vorhanden, verlangt sind 95 %"},
		{T("why.missing", "n", 1), "1 part is missing, there is no repair data", "1 Teil fehlt, Reparaturdaten gibt es nicht"},
		{T("why.missing", "n", 3), "3 parts are missing, there is no repair data", "3 Teile fehlen, Reparaturdaten gibt es nicht"},
		{short, "The film runs 1 second, 90 minutes were stated", "Film dauert 1 Sekunde, angekündigt sind 90 Minuten"},
		{T("why.contains", "file", "{file} {n}"), "Contains {file} {n}", "Enthält {file} {n}"},
		{Join(Raw("x"), Message{}, T("why.no_payload")), "x; Only accompanying files, no content", "x; Nur Begleitdateien, kein Inhalt"},
		{Join(Message{}, Raw("x")), "x", "x"},
		{Message{}, "", ""},
		{T("no.such.key"), "no.such.key", "no.such.key"},
	} {
		// The way through the database must not change anything
		for _, m := range []Message{c.message, Decode(c.message.Encode())} {
			if en, de := m.In("en"), m.In("de"); en != c.en || de != c.de {
				t.Errorf("%q, %q", en, de)
			}
		}
	}
	if got := T("error.login").In("fr"); got != T("error.login").In("en") {
		t.Errorf("unknown language: %q", got)
	}
}

func TestOldTextsStayReadable(t *testing.T) {
	for _, old := range []string{"", "2 Teile fehlen", `{"half`, "{}", `{"other": 1}`} {
		if got := Decode(old).In("en"); got != old {
			t.Errorf("%q becomes %q", old, got)
		}
	}
}

func TestChoose(t *testing.T) {
	for header, want := range map[string]string{
		"": "en", "de": "de", "de-AT,de;q=0.9,en;q=0.8": "de", "en-GB,de;q=0.9": "en", "fr,de;q=0.5": "de", "fr": "en",
		"en;q=0.2, de;q=0.3": "de", "de;q=0": "en", "*": "en", "de;q=x": "en", "DE": "de", ",;,=": "en",
	} {
		if got := Choose(header); got != want {
			t.Errorf("%q: %q instead of %q", header, got, want)
		}
	}
}

func TestLocalize(t *testing.T) {
	type entry struct {
		Detail Text `json:"detail"`
	}
	type list struct {
		Entries []entry `json:"entries"`
		Next    *entry  `json:"next"`
		Any     any     `json:"any"`
	}
	full := entry{Text{Message: T("error.login")}}
	value := list{[]entry{full, {}}, &full, []entry{full}}
	Localize(value, "de")
	raw, err := json.Marshal(value)
	want := `{"detail":"Benutzername oder Passwort stimmt nicht."}`
	if got := string(raw); err != nil || got != `{"entries":[`+want+`,{"detail":""}],"next":`+want+`,"any":[`+want+`]}` {
		t.Errorf("%s, %v", got, err)
	}
	Localize(nil, "de")
}
