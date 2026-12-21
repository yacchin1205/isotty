// Command fetch puts the files of a PDF.js release under dist/, for the
// pdfjs package to embed: `fetch <version> <integrity>`, run by go
// generate. It takes the release from npm and refuses one whose SHA-512
// does not match the integrity npm publishes for it.
package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha512"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// wanted says which files of the package the viewer serves. The decoders
// are kept as their script fallbacks, since the viewer's policy runs no
// WebAssembly.
func wanted(name string) bool {
	switch {
	case name == "LICENSE", name == "build/pdf.min.mjs", name == "build/pdf.worker.min.mjs":
		return true
	case strings.HasPrefix(name, "cmaps/"), strings.HasPrefix(name, "standard_fonts/"):
		return true
	case strings.HasPrefix(name, "wasm/") && (strings.HasSuffix(name, "_nowasm_fallback.js") || strings.HasPrefix(path.Base(name), "LICENSE")):
		return true
	}
	return false
}

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: fetch <version> <integrity>")
		os.Exit(2)
	}
	if err := fetch(os.Args[1], os.Args[2], "dist"); err != nil {
		fmt.Fprintln(os.Stderr, "fetch pdfjs:", err)
		os.Exit(1)
	}
}

func fetch(version, integrity, dist string) error {
	url := "https://registry.npmjs.org/pdfjs-dist/-/pdfjs-dist-" + version + ".tgz"
	resp, err := http.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s", url, resp.Status)
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	sum := sha512.Sum512(data)
	if got := "sha512-" + base64.StdEncoding.EncodeToString(sum[:]); got != integrity {
		return fmt.Errorf("%s has integrity %s, not %s", url, got, integrity)
	}
	if err := os.RemoveAll(dist); err != nil {
		return err
	}
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return err
	}
	archive := tar.NewReader(gz)
	written := 0
	for {
		header, err := archive.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		name, ok := strings.CutPrefix(header.Name, "package/")
		if !ok || header.Typeflag != tar.TypeReg || !wanted(name) || !filepath.IsLocal(name) {
			continue
		}
		target := filepath.Join(dist, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		body, err := io.ReadAll(archive)
		if err != nil {
			return err
		}
		if err := os.WriteFile(target, body, 0o644); err != nil {
			return err
		}
		written++
	}
	if written == 0 {
		return errors.New("the package held none of the files the viewer needs")
	}
	return os.WriteFile(filepath.Join(dist, "VERSION"), []byte(version+"\n"), 0o644)
}
