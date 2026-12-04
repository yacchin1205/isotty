// Package pdfjs holds PDF.js, which the viewer runs to show a PDF. It is
// not kept in the repository: `go generate` fetches the version named
// below from npm, checks it against its integrity, and puts the files the
// viewer needs under dist/, which is embedded. A build without it fails
// here, so no isotty is made without the viewer's PDF support. See
// docs/BROWSER.md.
package pdfjs

import "embed"

//go:generate go run ./fetch 6.5.438 sha512-vg8Pw1x+AFKy4AMDvhuWl5cOYV8d698UoEANoFFhc79hqXDnZQqnOXoxw3HG907WHOg1JYOvLhP756boddFxpA==

// Files is PDF.js as the viewer serves it: build/ the library and its
// worker, cmaps/ and standard_fonts/ for text whose fonts the PDF does not
// embed, wasm/ the decoders' script fallbacks, and the licenses.
//
//go:embed all:dist
var Files embed.FS
