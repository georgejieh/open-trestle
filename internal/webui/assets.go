package webui

import (
	"embed"
	"io/fs"
)

//go:embed dist
var built embed.FS

// Files is the built front end: index.html, favicon.svg and the hashed
// assets. ui/ holds its source; `npm run build` there writes dist.
func Files() fs.FS {
	files, err := fs.Sub(built, "dist")
	if err != nil {
		panic("the built web UI is missing")
	}
	return files
}
