// Package annone holds the annone viewer, in which the human reads a file
// and comments on it. It is not kept in the repository: `go generate`
// fetches the version named below from npm, checks it against its
// integrity, and puts the files the viewer page needs under dist/, which
// is embedded. A build without it fails here. See docs/OPEN.md.
package annone

import "embed"

//go:generate go run ../npmfetch annone 2026.12.1 sha512-yIy2i8D9uHL7UKdSWX9NbS9phmy6UdibpC94UriNpoJyf0xEOKx+GOATmmB+S33qh1deTJHCK+RdQXyKtBCShw== LICENSE dist/annone.js viewer.css

// Files is the viewer as the page loads it: dist/annone.js the viewer
// with what it is built on, viewer.css its style, and the license.
//
//go:embed all:dist
var Files embed.FS
