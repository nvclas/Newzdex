// Package i18n turns keys into sentences. The texts live in web/locales, one file
// per language, and are shared with the web interface.
package i18n

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"math"
	"path"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"newzdex/web"
)

// Fallback is used when someone asks for a language that does not exist.
const Fallback = "en"

// text has two forms if the wording depends on the argument n.
type text struct{ one, other string }

func (t *text) UnmarshalJSON(raw []byte) error {
	if raw[0] == '"' {
		err := json.Unmarshal(raw, &t.other)
		t.one = t.other
		return err
	}
	var forms struct{ One, Other string }
	err := json.Unmarshal(raw, &forms)
	t.one, t.other = forms.One, forms.Other
	return err
}

var texts = func() map[string]map[string]text {
	all := map[string]map[string]text{}
	names, _ := fs.Glob(web.Files, "locales/*.json")
	for _, name := range names {
		raw, err := fs.ReadFile(web.Files, name)
		if err != nil {
			panic(err)
		}
		entries := map[string]text{}
		if err := json.Unmarshal(raw, &entries); err != nil {
			panic(name + ": " + err.Error())
		}
		all[strings.TrimSuffix(path.Base(name), ".json")] = entries
	}
	return all
}()

// Languages lists what is available.
func Languages() []string { return slices.Sorted(maps.Keys(texts)) }

// Message is a text that has not been put into a language yet. It is stored like
// this, so a message written today can be read in another language tomorrow.
type Message struct {
	Key   string         `json:"key,omitempty"`
	Args  map[string]any `json:"args,omitempty"`
	Text  string         `json:"text,omitempty"` // verbatim, for names, patterns and foreign messages
	Parts []Message      `json:"parts,omitempty"`
}

// T builds a message from a key and pairs of name and value. Values may be
// messages themselves. A number called n selects singular or plural.
func T(key string, args ...any) Message {
	m := Message{Key: key}
	for i := 0; i+1 < len(args); i += 2 {
		if m.Args == nil {
			m.Args = map[string]any{}
		}
		m.Args[args[i].(string)] = args[i+1]
	}
	return m
}

// Raw is a text that is the same in every language.
func Raw(text string) Message { return Message{Text: text} }

// Join strings several messages together.
func Join(parts ...Message) Message {
	parts = slices.DeleteFunc(parts, Message.Empty)
	if len(parts) == 1 {
		return parts[0]
	}
	return Message{Parts: parts}
}

func (m Message) Empty() bool { return m.Key == "" && m.Text == "" && len(m.Parts) == 0 }

// Encode is the stored form, empty for an empty message.
func (m Message) Encode() string {
	if m.Empty() {
		return ""
	}
	raw, _ := json.Marshal(m)
	return string(raw)
}

// Decode reads the stored form. Anything else is taken verbatim: earlier versions
// stored finished sentences.
func Decode(stored string) (m Message) {
	if strings.HasPrefix(stored, "{") && json.Unmarshal([]byte(stored), &m) == nil && !m.Empty() {
		return m
	}
	return Raw(stored)
}

var placeholder = regexp.MustCompile(`\{(\w+)\}`)

// In puts the message into a language.
func (m Message) In(language string) string {
	if len(m.Parts) > 0 {
		parts := make([]string, len(m.Parts))
		for i, part := range m.Parts {
			parts[i] = part.In(language)
		}
		return strings.Join(parts, "; ")
	}
	if m.Key == "" {
		return m.Text
	}
	if texts[language] == nil {
		language = Fallback
	}
	forms, ok := texts[language][m.Key]
	if !ok {
		return m.Key
	}
	template := forms.other
	if n, counted := m.Args["n"]; counted && fmt.Sprint(n) == "1" {
		template = forms.one
	}
	return placeholder.ReplaceAllStringFunc(template, func(name string) string {
		value, ok := m.Args[name[1:len(name)-1]]
		if !ok {
			return name
		}
		return format(value, language)
	})
}

// format writes an argument. After a detour through the database numbers are
// float64 and messages are maps.
func format(value any, language string) string {
	switch value := value.(type) {
	case Message:
		return value.In(language)
	case map[string]any:
		raw, _ := json.Marshal(value)
		var m Message
		json.Unmarshal(raw, &m)
		return m.In(language)
	case float64:
		text := strconv.FormatFloat(math.Round(value*100)/100, 'f', -1, 64)
		if language == "de" {
			text = strings.Replace(text, ".", ",", 1)
		}
		return text
	}
	return fmt.Sprint(value)
}

// Text is a message for the outside world. As JSON it becomes a sentence.
type Text struct {
	Message
	Language string
}

func (t Text) String() string { return t.In(t.Language) }

func (t Text) MarshalJSON() ([]byte, error) { return json.Marshal(t.String()) }

func (t *Text) UnmarshalJSON(raw []byte) error { return json.Unmarshal(raw, &t.Text) }

// Error is an error whose text is meant for users.
type Error struct{ Message }

// E is T for errors.
func E(key string, args ...any) error { return &Error{T(key, args...)} }

func (e *Error) Error() string { return e.In(Fallback) }

// Choose picks the best language for an Accept-Language header.
func Choose(header string) string {
	best, quality := Fallback, 0.0
	for _, item := range strings.Split(header, ",") {
		tag, parameters, _ := strings.Cut(strings.TrimSpace(item), ";")
		q := 1.0
		if weight, ok := strings.CutPrefix(strings.TrimSpace(parameters), "q="); ok {
			q, _ = strconv.ParseFloat(weight, 64)
		}
		tag, _, _ = strings.Cut(strings.ToLower(tag), "-")
		if texts[tag] != nil && q > quality {
			best, quality = tag, q
		}
	}
	return best
}

// From finds the text for an error, whichever kind it is.
func From(err error) Message {
	var known *Error
	if errors.As(err, &known) {
		return known.Message
	}
	return Raw(err.Error())
}

// Localize sets the language of every Text inside a result. It reaches what sits
// in slices and behind pointers.
func Localize(value any, language string) { localize(reflect.ValueOf(value), language) }

func localize(v reflect.Value, language string) {
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		localize(v.Elem(), language)
	case reflect.Slice:
		for i := range v.Len() {
			localize(v.Index(i), language)
		}
	case reflect.Struct:
		if v.CanAddr() {
			if text, ok := v.Addr().Interface().(*Text); ok {
				text.Language = language
				return
			}
		}
		for i := range v.NumField() {
			if v.Type().Field(i).IsExported() {
				localize(v.Field(i), language)
			}
		}
	}
}
