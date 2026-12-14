package web

import (
	"embed"
	"io/fs"
	"net/http"
)

//go:embed index.html
var assets embed.FS

func Handler() http.Handler { f, _ := fs.Sub(assets, "."); return http.FileServer(http.FS(f)) }
