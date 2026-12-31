// Command npmfetch puts files of a release of an npm package under dist/,
// for a package of the viewer to embed: `npmfetch <package> <version>
// <integrity> <pattern>...`, run by go generate. It takes the release from
// npm, refuses one whose SHA-512 does not match the integrity npm
// publishes for it, and keeps the files whose path in the package matches
// one of the patterns, as path.Match reads them.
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

func main() {
	if len(os.Args) < 5 {
		fmt.Fprintln(os.Stderr, "usage: npmfetch <package> <version> <integrity> <pattern>...")
		os.Exit(2)
	}
	if err := fetch(os.Args[1], os.Args[2], os.Args[3], os.Args[4:], "dist"); err != nil {
		fmt.Fprintf(os.Stderr, "fetch %s: %v\n", os.Args[1], err)
		os.Exit(1)
	}
}

func fetch(name, version, integrity string, patterns []string, dist string) error {
	wanted := func(file string) (bool, error) {
		for _, pattern := range patterns {
			if matched, err := path.Match(pattern, file); matched || err != nil {
				return matched, err
			}
		}
		return false, nil
	}
	url := "https://registry.npmjs.org/" + name + "/-/" + name + "-" + version + ".tgz"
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
		file, ok := strings.CutPrefix(header.Name, "package/")
		if !ok || header.Typeflag != tar.TypeReg || !filepath.IsLocal(file) {
			continue
		}
		keep, err := wanted(file)
		if err != nil {
			return err
		}
		if !keep {
			continue
		}
		target := filepath.Join(dist, filepath.FromSlash(file))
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
		return errors.New("the package held none of the files asked for")
	}
	return os.WriteFile(filepath.Join(dist, "VERSION"), []byte(version+"\n"), 0o644)
}
