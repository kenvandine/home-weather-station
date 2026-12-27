// Package web embeds the browser app.
package web

import "embed"

// FS holds the static files.
//
//go:embed index.html *.css *.js *.svg *.png *.woff2 *.txt
var FS embed.FS
