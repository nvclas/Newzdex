package server

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"
	"time"
)

// staticFiles delivers the built-in interface. The browser asks briefly every time
// but only loads files again after an update.
func staticFiles(files fs.FS) http.Handler {
	type asset struct {
		content []byte
		kind    string
		etag    string
	}
	assets := map[string]asset{}
	fs.WalkDir(files, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		content, err := fs.ReadFile(files, name)
		assets["/"+name] = asset{content, contentType(name), fmt.Sprintf(`"%x"`, sha256.Sum256(content))}
		return err
	})
	assets["/"] = assets["/index.html"]

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		file, ok := assets[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", file.kind)
		w.Header().Set("ETag", file.etag)
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(file.content))
	})
}

// contentType does not depend on the system, since the slim container has no list of
// its own.
func contentType(name string) string {
	switch extension := path.Ext(name); extension {
	case ".js":
		return "text/javascript; charset=utf-8"
	case ".woff2":
		return "font/woff2"
	case ".svg":
		return "image/svg+xml"
	default:
		kind := mime.TypeByExtension(extension)
		if strings.HasPrefix(kind, "text/") && !strings.Contains(kind, "charset") {
			kind += "; charset=utf-8"
		}
		return kind
	}
}
