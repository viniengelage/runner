// Package dashboard serves the web UI embedded in the binary.
//
// This is a temporary single-file UI to watch the runner while it is being
// built; phase 9 replaces it with the React dashboard (docs/decisions/004-dashboard.md).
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
