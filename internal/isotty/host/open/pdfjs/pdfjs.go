// Package pdfjs holds PDF.js, which the viewer runs to show a PDF. It is
// not kept in the repository: `go generate` fetches the version named
// below from npm, checks it against its integrity, and puts the files the
// viewer needs under dist/, which is embedded. A build without it fails
// here, so no isotty is made without the viewer's PDF support. See
// docs/OPEN.md.
package pdfjs

import "embed"

//go:generate go run ../npmfetch pdfjs-dist 6.5.438 sha512-vg8Pw1x+AFKy4AMDvhuWl5cOYV8d698UoEANoFFhc79hqXDnZQqnOXoxw3HG907WHOg1JYOvLhP756boddFxpA== LICENSE build/pdf.min.mjs build/pdf.worker.min.mjs cmaps/* standard_fonts/* wasm/*_nowasm_fallback.js wasm/LICENSE*

// Files is PDF.js as the viewer serves it: build/ the library and its
// worker, cmaps/ and standard_fonts/ for text whose fonts the PDF does not
// embed, wasm/ the decoders as their script fallbacks, since the viewer's
// policy runs no WebAssembly, and the licenses.
//
//go:embed all:dist
var Files embed.FS
