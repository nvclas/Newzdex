package server

import (
	"encoding/xml"
	"io"
	"net/http"
	"strings"
)

// Structure of the Newznab answers. The same types produce XML and, with o=json, the
// JSON that is common for Newznab, where attributes are found under "@attributes".

type errorXML struct {
	XMLName     xml.Name `xml:"error" json:"-"`
	Code        int      `xml:"code,attr" json:"code"`
	Description string   `xml:"description,attr" json:"description"`
}

type capsXML struct {
	XMLName      xml.Name        `xml:"caps" json:"-"`
	Server       serverXML       `xml:"server" json:"server"`
	Limits       limitsXML       `xml:"limits" json:"limits"`
	Retention    retentionXML    `xml:"retention" json:"retention"`
	Registration registrationXML `xml:"registration" json:"registration"`
	Searching    searchingXML    `xml:"searching" json:"searching"`
	Categories   struct {
		List []categoryXML `xml:"category" json:"category"`
	} `xml:"categories" json:"categories"`
}

type serverXML struct {
	Version string `xml:"version,attr" json:"version"`
	Title   string `xml:"title,attr" json:"title"`
}

type limitsXML struct {
	Max     int `xml:"max,attr" json:"max"`
	Default int `xml:"default,attr" json:"default"`
}

type retentionXML struct {
	Days int `xml:"days,attr" json:"days"`
}

type registrationXML struct {
	Available string `xml:"available,attr" json:"available"`
	Open      string `xml:"open,attr" json:"open"`
}

type searchingXML struct {
	Search searchXML `xml:"search" json:"search"`
	TV     searchXML `xml:"tv-search" json:"tv-search"`
	Movie  searchXML `xml:"movie-search" json:"movie-search"`
	Audio  searchXML `xml:"audio-search" json:"audio-search"`
	Book   searchXML `xml:"book-search" json:"book-search"`
}

type searchXML struct {
	Available string `xml:"available,attr" json:"available"`
	Params    string `xml:"supportedParams,attr" json:"supportedParams"`
}

type categoryXML struct {
	ID       int              `xml:"id,attr" json:"id"`
	Name     string           `xml:"name,attr" json:"name"`
	Children []subcategoryXML `xml:"subcat" json:"subcat,omitempty"`
}

type subcategoryXML struct {
	ID   int    `xml:"id,attr" json:"id"`
	Name string `xml:"name,attr" json:"name"`
}

type rssXML struct {
	XMLName   xml.Name   `xml:"rss" json:"-"`
	Version   string     `xml:"version,attr" json:"-"`
	Namespace string     `xml:"xmlns:newznab,attr" json:"-"`
	Channel   channelXML `xml:"channel" json:"channel"`
}

type channelXML struct {
	Title       string      `xml:"title" json:"title"`
	Description string      `xml:"description" json:"description"`
	Link        string      `xml:"link" json:"link"`
	Response    responseXML `xml:"newznab:response" json:"response"`
	Items       []itemXML   `xml:"item" json:"item"`
}

type responseXML struct {
	Offset int `xml:"offset,attr" json:"offset"`
	Total  int `xml:"total,attr" json:"total"`
}

type itemXML struct {
	Title       string         `xml:"title" json:"title"`
	GUID        guidXML        `xml:"guid" json:"guid"`
	Link        string         `xml:"link" json:"link"`
	Comments    string         `xml:"comments" json:"comments"`
	Date        string         `xml:"pubDate" json:"pubDate"`
	Category    string         `xml:"category" json:"category"`
	Description string         `xml:"description" json:"description"`
	Enclosure   enclosureXML   `xml:"enclosure" json:"enclosure"`
	Attributes  []attributeXML `xml:"newznab:attr" json:"attr"`
}

type guidXML struct {
	Permalink bool   `xml:"isPermaLink,attr"`
	Value     string `xml:",chardata"`
}

type enclosureXML struct {
	URL    string `xml:"url,attr" json:"url"`
	Length int64  `xml:"length,attr" json:"length"`
	Type   string `xml:"type,attr" json:"type"`
}

type attributeXML struct {
	Name  string `xml:"name,attr" json:"name"`
	Value string `xml:"value,attr" json:"value"`
}

func (s *Server) writeNewznab(w http.ResponseWriter, r *http.Request, value any, root string) {
	if strings.EqualFold(r.URL.Query().Get("o"), "json") {
		writeJSON(w, http.StatusOK, newznabJSON(value))
		return
	}
	kind := "application/xml"
	if root == "rss" {
		kind = "application/rss+xml"
	}
	w.Header().Set("Content-Type", kind+"; charset=utf-8")
	io.WriteString(w, xml.Header)
	encoder := xml.NewEncoder(w)
	encoder.Encode(value)
}

// attributes wraps a value the way Newznab represents XML attributes in JSON.
type attributes struct {
	Values any `json:"@attributes"`
}

func newznabJSON(value any) any {
	switch value := value.(type) {
	case errorXML:
		return map[string]any{"error": attributes{value}}
	case rssXML:
		items := make([]map[string]any, len(value.Channel.Items))
		for i, item := range value.Channel.Items {
			attrs := make([]attributes, len(item.Attributes))
			for j, attribute := range item.Attributes {
				attrs[j] = attributes{attribute}
			}
			items[i] = map[string]any{"title": item.Title, "guid": item.GUID.Value, "link": item.Link,
				"comments": item.Comments, "pubDate": item.Date, "category": item.Category,
				"description": item.Description, "enclosure": attributes{item.Enclosure}, "attr": attrs}
		}
		channel := value.Channel
		return map[string]any{"@attributes": map[string]string{"version": "2.0"}, "channel": map[string]any{
			"title": channel.Title, "description": channel.Description, "link": channel.Link,
			"response": attributes{channel.Response}, "item": items}}
	}
	return value
}
