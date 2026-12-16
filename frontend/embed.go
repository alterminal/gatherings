// Package frontend embeds the built React single-page application — the
// output of `pnpm build` in this directory — so the Go server can ship and
// host it from the same binary. Build the front end before `go build`; see
// frontend/README.md.
package frontend

import "embed"

// Dist holds the production build under dist/: index.html, the hashed
// assets/ bundle and the public files copied from public/ (favicon.svg).
//
//go:embed all:dist
var Dist embed.FS
