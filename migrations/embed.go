// Package migrations embeds the SQL files into the binary, so a deploy is a
// single executable with no files to copy alongside it.
package migrations

import "embed"

//go:embed *.sql
var FS embed.FS
