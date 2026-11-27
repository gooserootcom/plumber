// Package docexample embeds the walkthrough pipelines under docs/example so the server
// lists them with the other examples (Docs page, New pipeline → From a template).
package docexample

import "embed"

// Files holds each walkthrough's goose.yml at "<dir>/goose.yml".
//
//go:embed */goose.yml
var Files embed.FS
