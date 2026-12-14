//go:build !noweb

package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

func distFS() (fs.FS, error) { return fs.Sub(dist, "dist") }
