//go:build embed_ui

package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var embedded embed.FS

func DistFS() fs.FS {
	sub, err := fs.Sub(embedded, "dist")
	if err != nil {
		return nil
	}
	return sub
}
