package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var distFiles embed.FS

// Dist returns the embedded frontend build rooted at the dist directory.
func Dist() fs.FS {
	dist, err := fs.Sub(distFiles, "dist")
	if err != nil {
		panic(err)
	}
	return dist
}
