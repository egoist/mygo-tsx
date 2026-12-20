// Package tsxtypes holds the npm package @egoist/mygo-tsx-types, the
// TypeScript declarations of TSX apps, for `mygo-tsx init` to write into
// new projects until the package is published.
package tsxtypes

import "embed"

// Files are the package's files: package.json, index.d.ts and README.md.
//
//go:embed package.json index.d.ts README.md
var Files embed.FS
