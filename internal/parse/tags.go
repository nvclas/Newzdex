package parse

import (
	"slices"
	"strings"
)

// Facet is an attribute with all the values to choose from in the search.
type Facet struct {
	Name   string  `json:"name"`
	Values []Value `json:"values"`
}

type Value struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

const (
	languageTag = "language"
	groupTag    = "release_group"
)

// Facets are the attributes with a fixed set of values.
var Facets = func() []Facet {
	spoken := Facet{Name: languageTag}
	for _, l := range languages {
		spoken.Values = append(spoken.Values, Value{l.code, LanguageName(l.code)})
	}
	list := []Facet{spoken}
	for _, t := range traits {
		facet := Facet{Name: t.name}
		best := slices.SortedStableFunc(slices.Values(t.labels), func(a, b label) int { return b.points - a.points })
		for _, l := range best {
			facet.Values = append(facet.Values, Value{l.search, l.name})
		}
		list = append(list, facet)
	}
	return list
}()

// TagNames are all attributes that can be filtered by.
var TagNames = func() []string {
	names := []string{groupTag}
	for _, facet := range Facets {
		names = append(names, facet.Name)
	}
	return names
}()

// Tags are markers like "resolution:2160p" for the search filters. Unlike words,
// they do not confuse the language with a "German" in the title.
func (a Attributes) Tags() (tags []string) {
	for _, t := range traits {
		if value := t.value(a); value != "" {
			tags = append(tags, t.name+":"+value)
		}
	}
	for _, code := range a.Languages {
		tags = append(tags, languageTag+":"+code)
	}
	if a.Group != "" {
		tags = append(tags, groupTag+":"+strings.ToLower(a.Group))
	}
	return tags
}

// Tag returns the marker for a value like "4k", "Blu-ray" or "German", and "" if
// this attribute has no such value.
func Tag(name, text string) string {
	value := ""
	switch text = strings.TrimSpace(text); {
	case text == "":
	case name == groupTag:
		value = strings.ToLower(text)
	case name == languageTag:
		value = LanguageCode(text)
	default:
		at := slices.IndexFunc(traits, func(t trait) bool { return t.name == name })
		if at < 0 {
			return ""
		}
		for _, l := range traits[at].labels {
			if strings.EqualFold(text, l.search) || strings.EqualFold(text, l.name) || l.re.FindString(text) == text {
				return name + ":" + l.search
			}
		}
	}
	if value == "" {
		return ""
	}
	return name + ":" + value
}
