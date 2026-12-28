package webui

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var distEmbed embed.FS

// DistFS returns the embedded frontend dist filesystem.
func DistFS() fs.FS {
	sub, errSub := fs.Sub(distEmbed, "dist")
	if errSub != nil {
		panic(errSub)
	}
	return sub
}
