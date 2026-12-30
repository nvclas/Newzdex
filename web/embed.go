// Package web contains the files of the web interface.
package web

import "embed"

//go:embed index.html css js fonts icon.svg locales
var Files embed.FS
