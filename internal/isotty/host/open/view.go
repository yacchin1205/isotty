package open

import (
	"bytes"
	_ "embed"
	"fmt"
	"html"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"unicode/utf8"

	"github.com/yazawa/isotty/internal/isotty/host/open/annone"
	"github.com/yazawa/isotty/internal/isotty/host/open/pdfjs"
)

//go:embed assets/page.css
var pageStyle []byte

//go:embed assets/page.js
var pageScript []byte

// viewerPolicy is sent with the viewer page. The page is the server's own
// code, the annone viewer and the script that gives it the file and keeps
// the comments, so its script runs and it talks back to the server. What
// the VM wrote is in it only as what the viewer makes of the file it
// reads: text, an image, a Markdown page, a notebook's cells with an
// output in a frame that runs no script. The page loads nothing from
// anywhere else; an image a notebook holds in itself is of the file.
//
// A PDF is drawn by PDF.js, which is the server's too and runs under the
// same policy: its worker is a script of the server's, it runs no script
// the PDF holds, and the policy lets it neither evaluate code nor compile
// WebAssembly.
//
// The one place the page reaches beyond the server is the review tool,
// when the human chooses to write on the file by hand: the viewer passes
// a picture of a part of the file through it to their device, sealed, and
// takes back what they wrote.
func (f *Files) viewerPolicy() string {
	return "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self' " + strings.TrimSuffix(f.reviewTool, "/") + "; font-src 'self'; media-src 'self'; frame-src 'self'"
}

// kind is how the viewer shows a file, which decides what a comment can
// point at: lines of a text, a block of a Markdown page, a spot on an
// image, a moment of a video or a sound, a cell of a notebook, its lines
// or one of its outputs, or the file as a whole.
type kind string

const (
	kindMarkdown kind = "markdown"
	kindText     kind = "text"
	kindImage    kind = "image"
	kindMedia    kind = "media"
	kindNotebook kind = "notebook"
	kindPDF      kind = "pdf"
	kindModel    kind = "model"
	kindOther    kind = "other"
)

func isImage(rel string) bool {
	switch strings.ToLower(path.Ext(rel)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".svg", ".bmp", ".avif":
		return true
	}
	return false
}

// mediaElement is the HTML element that plays the file, by its name; ""
// for a file that is not a video or a sound. Whether the browser plays it
// depends on its codec, which the name does not tell.
func mediaElement(rel string) string {
	switch strings.ToLower(path.Ext(rel)) {
	case ".mp4", ".m4v", ".webm", ".mov":
		return "video"
	case ".mp3", ".wav", ".m4a", ".aac", ".ogg", ".oga", ".opus", ".flac":
		return "audio"
	}
	return ""
}

func isMarkdown(rel string) bool {
	switch strings.ToLower(path.Ext(rel)) {
	case ".md", ".markdown":
		return true
	}
	return false
}

func escapePath(rel string) string {
	segments := strings.Split(rel, "/")
	for i, segment := range segments {
		segments[i] = url.PathEscape(segment)
	}
	return strings.Join(segments, "/")
}

// classify decides how the file is shown. A text is what is valid UTF-8
// without NUL bytes, judged on its first kilobytes.
func classify(rel string, file io.ReadSeeker) (kind, error) {
	switch {
	case isImage(rel):
		return kindImage, nil
	case mediaElement(rel) != "":
		return kindMedia, nil
	case strings.ToLower(path.Ext(rel)) == ".pdf":
		return kindPDF, nil
	case strings.EqualFold(path.Ext(rel), ".ipynb"):
		return kindNotebook, nil
	case strings.EqualFold(path.Ext(rel), ".stl"):
		return kindModel, nil
	case isMarkdown(rel):
		return kindMarkdown, nil
	}
	head := make([]byte, 8192)
	n, err := io.ReadFull(file, head)
	if err != nil && err != io.ErrUnexpectedEOF && err != io.EOF {
		return "", err
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	head = head[:n]
	if bytes.IndexByte(head, 0) >= 0 {
		return kindOther, nil
	}
	// A sample cut from a longer file may end inside a character.
	for i := 0; i < utf8.UTFMax && n == cap(head) && !utf8.Valid(head); i++ {
		head = head[:len(head)-1]
	}
	if !utf8.Valid(head) {
		return kindOther, nil
	}
	return kindText, nil
}

// view answers the browser with the page for a file: the viewer, told
// which file to read and how to show it.
func (f *Files) view(w http.ResponseWriter, r *http.Request) {
	if r.Host != f.listener.Addr().String() {
		http.NotFound(w, r)
		return
	}
	hostPath, rel, err := f.locate(r.PathValue("path"))
	if err != nil || f.kept(rel) {
		http.NotFound(w, r)
		return
	}
	file, err := os.Open(hostPath)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	shown, err := classify(rel, file)
	if err != nil {
		http.Error(w, "reading the file failed", http.StatusInternalServerError)
		return
	}
	prefix := "/" + f.token + "/"
	w.Header().Set("Content-Security-Policy", f.viewerPolicy())
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprintf(w, `<!doctype html>
<html><head><meta charset="utf-8"><title>%s</title><link rel="stylesheet" href="%sviewer.css"><link rel="stylesheet" href="%spage.css"></head>
<body data-name="%s" data-kind="%s" data-raw="%sraw/%s" data-reviews="%sreviews/%s" data-handwriting="%shandwriting/%s" data-review-tool="%s" data-files="%s" data-pdfjs="%spdfjs/">
<div id="place"></div><p id="notice" role="status"></p>
<script type="module" src="%spage.js"></script></body></html>
`, html.EscapeString(path.Base(rel)), prefix, prefix, html.EscapeString(rel), shown, prefix, escapePath(rel), prefix, escapePath(rel), prefix, escapePath(rel), html.EscapeString(f.reviewTool), prefix, prefix, prefix)
}

// viewer serves the annone viewer from what the build embedded.
func (f *Files) viewer(contentType, name string) http.HandlerFunc {
	body, err := annone.Files.ReadFile("dist/" + name)
	if err != nil {
		panic(err)
	}
	return f.asset(contentType, body)
}

func (f *Files) asset(contentType string, body []byte) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Host != f.listener.Addr().String() {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Write(body)
	}
}

// pdfjs serves PDF.js, which the viewer imports to draw a PDF, from what
// the build embedded.
func (f *Files) pdfjs(w http.ResponseWriter, r *http.Request) {
	if r.Host != f.listener.Addr().String() {
		http.NotFound(w, r)
		return
	}
	name := r.PathValue("path")
	body, err := fs.ReadFile(pdfjs.Files, "dist/"+name)
	if err != nil || !fs.ValidPath(name) {
		http.NotFound(w, r)
		return
	}
	contentType := "application/octet-stream"
	switch path.Ext(name) {
	case ".mjs", ".js":
		contentType = "text/javascript; charset=utf-8"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Write(body)
}
