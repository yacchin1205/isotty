// Package annone holds the annone viewer, in which the human reads a file
// and comments on it. It is not kept in the repository: `go generate`
// fetches the version named below from npm, checks it against its
// integrity, and puts the files the viewer page needs under dist/, which
// is embedded. A build without it fails here. See docs/OPEN.md.
package annone

import "embed"

//go:generate go run ../npmfetch annone 2027.1.0 sha512-Moj51mmQfV+kqYxlqKuRSa4K2vL5oDogyqGcgruYNv7HlR2t3NUTZLVBwVGxGka/UgoD2PgBK0LL4BcCYP5Etg== LICENSE dist/annone.js dist/model.js viewer.css

// Files is the viewer as the page loads it: dist/annone.js the viewer
// with what it is built on, viewer.css its style, and the license.
//
//go:embed all:dist
var Files embed.FS
