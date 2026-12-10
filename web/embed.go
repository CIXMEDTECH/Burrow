// Package web embeds the built admin console (web/dist).
//
// Build it with `npm ci && npm run build` in this directory before
// `go build`; the Dockerfile does this automatically.
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// Dist returns the built files.
func Dist() fs.FS {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err)
	}
	return sub
}
