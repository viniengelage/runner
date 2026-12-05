// Package runner holds files the binary embeds from outside any Go package:
// the docs site's pages, which the MCP server serves to agents.
package runner

import "embed"

//go:embed site/content/docs docs/protocol.md docs/protocol.pt-BR.md
var Docs embed.FS
