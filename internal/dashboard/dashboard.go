// Package dashboard serves the web UI embedded in the binary. static/ is the
// output of `bun run build` in web/ (docs/decisions/009-preact-dashboard.md); it
// is committed so `go build` needs no Node toolchain. static/lab.html is the
// older single-file UI, kept for the study labs.
package dashboard

import (
	"embed"
	"io/fs"
	"net/http"
)

//go:embed static
var static embed.FS

func Handler() http.Handler {
	sub, _ := fs.Sub(static, "static")
	return http.FileServerFS(sub)
}
