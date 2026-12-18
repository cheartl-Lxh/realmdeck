//go:build !embed_ui

package web

import (
	"io/fs"
	"os"
)

// DistFS falls back to local web/dist during development when built without -tags embed_ui.
func DistFS() fs.FS {
	if _, err := os.Stat("web/dist/index.html"); err == nil {
		return os.DirFS("web/dist")
	}
	return nil
}
