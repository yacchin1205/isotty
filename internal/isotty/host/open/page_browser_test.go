//go:build browser

package open

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/chromedp/chromedp"
)

// How the viewer shows a file and takes a comment is the annone viewer's
// to answer for. What is isotty's is tested here: that its page gives the
// viewer each kind of file under the page's policy, finds the files a page
// names, and keeps what the human says where the VM reads it.

// until waits for what the page shows to be so.
func until(expression string) chromedp.Action[chromedp.Void] {
	return chromedp.Poll[chromedp.Void](expression, chromedp.WithPollingTimeout(30*time.Second))
}

// A button of a comment, by what it says.
func pressable(label string) string {
	return fmt.Sprintf(`[...document.querySelectorAll('.comments .list li button')].find((b) => b.textContent === %q)`, label)
}

func press(label string) chromedp.Action[chromedp.Void] {
	return chromedp.Evaluate[chromedp.Void](pressable(label) + `.click()`)
}

func pngBytes(t *testing.T, width, height int) []byte {
	t.Helper()
	var out bytes.Buffer
	if err := png.Encode(&out, image.NewRGBA(image.Rect(0, 0, width, height))); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestThePageShowsEachKindOfFileUnderItsPolicy(t *testing.T) {
	project := t.TempDir()
	write := func(name string, body []byte) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(filepath.Join(project, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(project, name), body, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	figure := pngBytes(t, 40, 20)
	write("notes.txt", []byte("one\ntwo\n"))
	write("docs/figs/figure.png", figure)
	write("docs/report.md", []byte("# Report\n\n![a figure](figs/figure.png)\n\n[the notes](../notes.txt) and [out of the project](../../etc/passwd)\n"))
	notebook, err := json.Marshal(map[string]any{"nbformat": 4, "cells": []any{map[string]any{
		"cell_type": "code", "execution_count": 1, "source": "plot()",
		"outputs": []any{
			map[string]any{"output_type": "display_data", "data": map[string]any{"image/png": base64.StdEncoding.EncodeToString(figure)}},
			map[string]any{"output_type": "execute_result", "data": map[string]any{"text/html": "<table><tr><td>in a table</td></tr></table>"}},
		},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	write("work.ipynb", notebook)
	write("data.bin", []byte{0, 1, 2})
	writePDF(t, filepath.Join(project, "paper.pdf"), 1, "Hello", "日本語")
	write("pyramid.stl", []byte(pyramidSTL))
	files := newFiles(t, project, func() error { return nil })
	ctx, said, stop := startBrowser(t)
	defer stop()
	prefix := "/" + files.token + "/"

	// What is seen of each file once the viewer has it on the page.
	for _, shown := range []struct{ name, seen, want string }{
		{"notes.txt", `document.querySelector('[aria-label="Line 2"]')`, `"2"`},
		{"docs/report.md", `document.querySelector('img[alt="a figure"]')?.naturalWidth`, `40`},
		{"docs/figs/figure.png", `document.querySelector('img[alt="docs/figs/figure.png"]')?.naturalWidth`, `40`},
		{"work.ipynb", `document.querySelector('.output img')?.naturalWidth`, `40`},
		{"paper.pdf", `document.querySelectorAll('.canvas.drawn').length`, `1`},
		// The model is drawn, with its axes named beside it.
		{"pyramid.stl", `[...document.querySelectorAll('.model-view .axis')].map((name) => name.textContent).join('')`, `"XYZ"`},
		{"data.bin", `document.querySelector('[aria-label="New comment"] .where')`, `"Comment on the whole file"`},
	} {
		value := `(() => { const seen = ` + shown.seen + `; return JSON.stringify(seen instanceof Element ? seen.textContent : seen) ?? 'nothing'; })()`
		if err := chromedp.Do(ctx, chromedp.Navigate(files.url(shown.name)), until(value+` === `+fmt.Sprintf("%q", shown.want))); err != nil {
			got, _ := chromedp.Run(ctx, chromedp.Evaluate[string](value))
			t.Fatalf("%s: %v; the page shows %s, want %s; the browser said %q", shown.name, err, got, shown.want, said())
		}
	}

	// The files a Markdown page names are found from its own directory; a
	// path that leaves the project is no link.
	if err := chromedp.Do(ctx, chromedp.Navigate(files.url("docs/report.md")), chromedp.WaitVisible(chromedp.CSS(`img[alt="a figure"]`))); err != nil {
		t.Fatalf("%v; the browser said %q", err, said())
	}
	links, err := chromedp.Run(ctx, chromedp.Evaluate[string](`[...document.querySelectorAll('.md a')].map((a) => a.textContent + ' ' + a.getAttribute('href')).join('; ') + '; ' + document.querySelector('img[alt="a figure"]').getAttribute('src')`))
	if err != nil {
		t.Fatalf("%v; the browser said %q", err, said())
	}
	if want := "the notes " + prefix + "view/notes.txt; out of the project null; " + prefix + "raw/docs/figs/figure.png"; links != want {
		t.Fatalf("the page's links and image: %s, want %s", links, want)
	}
	if complaints := said(); len(complaints) > 0 {
		t.Fatalf("the browser complained: %q", complaints)
	}
}

func TestWhatTheHumanSaysInThePageIsKeptForTheVM(t *testing.T) {
	project := t.TempDir()
	if err := os.WriteFile(filepath.Join(project, "notes.txt"), []byte("one\ntwo\nthree\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	files := newFiles(t, project, func() error { return nil })
	ctx, said, stop := startBrowser(t)
	defer stop()
	do := func(actions ...chromedp.Action[chromedp.Void]) {
		t.Helper()
		if err := chromedp.Do(ctx, actions...); err != nil {
			t.Fatalf("%v; the browser said %q", err, said())
		}
	}
	keptComments := func() []Comment {
		t.Helper()
		comments, err := readLines[Comment](filepath.Join(project, reviewsDir, "notes.txt.jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		return comments
	}
	listed := `document.querySelectorAll('.comments .list li').length`

	do(
		chromedp.Navigate(files.url("notes.txt")),
		chromedp.Click(chromedp.CSS(`[aria-label="Line 2"]`)),
		chromedp.SendKeys(chromedp.CSS(`[aria-label="Your comment"]`), "why two?"),
		chromedp.Click(chromedp.CSS(`[aria-label="New comment"] button[type="submit"]`)),
		until(listed+` === 1`),
	)
	kept := keptComments()
	if len(kept) != 1 || kept[0].Body != "why two?" || fmt.Sprint(kept[0].Anchor.Lines) != "[2 2]" || kept[0].Resolved {
		t.Fatalf("kept after a comment: %+v", kept)
	}

	// The comment is there when the file is shown again, and is marked
	// resolved and removed from there.
	do(
		chromedp.Navigate(files.url("notes.txt")),
		chromedp.WaitVisible(chromedp.CSS(`.comments .list li input[type="checkbox"]`)),
		chromedp.Click(chromedp.CSS(`.comments .list li input[type="checkbox"]`)),
		until(`document.querySelectorAll('.comments .list li.resolved').length === 1`),
	)
	if kept := keptComments(); len(kept) != 1 || !kept[0].Resolved {
		t.Fatalf("kept after resolving: %+v", kept)
	}
	do(
		press("Delete"),
		until(pressable("Delete it")),
		press("Delete it"),
		until(listed+` === 0`),
	)
	if kept := keptComments(); len(kept) != 0 {
		t.Fatalf("kept after removing: %+v", kept)
	}
	if complaints := said(); len(complaints) > 0 {
		t.Fatalf("the browser complained: %q", complaints)
	}
}

// writePDF writes a PDF of the given number of pages, each with a line
// of Latin text in Helvetica and a line of Japanese in HeiseiMin-W3,
// neither embedded, so that the viewer has to bring the standard font
// data and the character maps.
func writePDF(t *testing.T, name string, pages int, latin, japanese string) {
	t.Helper()
	var units []string
	for _, u := range utf16.Encode([]rune(japanese)) {
		units = append(units, fmt.Sprintf("%04X", u))
	}
	stream := fmt.Sprintf("BT /F1 24 Tf 72 700 Td (%s) Tj ET\nBT /F2 24 Tf 72 600 Td <%s> Tj ET\n", latin, strings.Join(units, ""))
	// The pages are objects 8 and on, all of them with the same content.
	var kids []string
	for i := range pages {
		kids = append(kids, fmt.Sprintf("%d 0 R", 8+i))
	}
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), pages),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
		"<< /Type /Font /Subtype /Type0 /BaseFont /HeiseiMin-W3 /Encoding /UniJIS-UCS2-H /DescendantFonts [5 0 R] >>",
		"<< /Type /Font /Subtype /CIDFontType0 /BaseFont /HeiseiMin-W3 /CIDSystemInfo << /Registry (Adobe) /Ordering (Japan1) /Supplement 2 >> /FontDescriptor 7 0 R >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", len(stream), stream),
		"<< /Type /FontDescriptor /FontName /HeiseiMin-W3 /Flags 6 /FontBBox [0 -141 1000 859] /ItalicAngle 0 /Ascent 859 /Descent -141 /CapHeight 709 /StemV 69 >>",
	}
	for range pages {
		objects = append(objects, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 3 0 R /F2 4 0 R >> >> /Contents 6 0 R >>")
	}
	var out strings.Builder
	out.WriteString("%PDF-1.4\n")
	offsets := make([]int, len(objects))
	for i, object := range objects {
		offsets[i] = out.Len()
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", i+1, object)
	}
	xref := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)
	for _, offset := range offsets {
		fmt.Fprintf(&out, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xref)
	if err := os.WriteFile(name, []byte(out.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

// startBrowser starts the browser ISOTTY_TEST_CHROME names with a tab
// open. said is what the browser has complained of so far; stop closes it,
// after which said is everything.
func startBrowser(t *testing.T) (ctx context.Context, said func() []string, stop func()) {
	t.Helper()
	chrome := os.Getenv("ISOTTY_TEST_CHROME")
	if chrome == "" {
		t.Fatal("ISOTTY_TEST_CHROME names no browser")
	}
	// What the browser prints, for a browser that does not start.
	var output bytes.Buffer
	var outputMu sync.Mutex
	// A machine that runs the tests has no graphics card, and a browser
	// draws a 3D model without one only when it is told to.
	allocator, cancel := chromedp.NewExecAllocator(context.Background(), append(chromedp.DefaultExecAllocatorOptions[:], chromedp.ExecPath(chrome), chromedp.WindowSize(1000, 1200), chromedp.NoSandbox, chromedp.Flag("enable-unsafe-swiftshader", true), chromedp.CombinedOutput(lockedWriter{&outputMu, &output}))...)
	t.Cleanup(cancel)
	ctx, cancel = chromedp.NewContext(allocator)
	t.Cleanup(cancel)
	// A browser's first start on a fresh machine takes a while.
	ctx, cancel = context.WithTimeout(ctx, 90*time.Second)
	t.Cleanup(cancel)

	// What the browser complains of: a policy violation, a script error, a
	// file it could not load.
	var mu sync.Mutex
	var complaints []string
	// The tab is opened first, so that Console does not start it alongside.
	if err := chromedp.Do(ctx); err != nil {
		outputMu.Lock()
		defer outputMu.Unlock()
		t.Fatalf("%v; the browser printed:\n%s", err, output.String())
	}
	messages := chromedp.Console(ctx)
	read := make(chan struct{})
	go func() {
		defer close(read)
		for m, err := range messages {
			if err != nil {
				return
			}
			// Chrome asks for the site's icon on its own, not the page; the
			// server has none.
			if strings.HasSuffix(m.URL, "/favicon.ico") {
				continue
			}
			if m.Type == chromedp.ConsoleError || m.Type == chromedp.ConsoleException || m.Type == chromedp.ConsoleWarning {
				mu.Lock()
				complaints = append(complaints, m.String()+" ("+m.URL+")")
				mu.Unlock()
			}
		}
	}()
	said = func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), complaints...)
	}
	return ctx, said, func() {
		cancel()
		<-read
	}
}

// lockedWriter lets the browser's output be read while it writes.
type lockedWriter struct {
	mu  *sync.Mutex
	buf *bytes.Buffer
}

func (w lockedWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.Write(p)
}

// A pyramid on a square, as an STL written as text.
const pyramidSTL = `solid pyramid
facet normal 0 0 -1
outer loop
vertex 0 0 0
vertex 10 10 0
vertex 10 0 0
endloop
endfacet
facet normal 0 0 -1
outer loop
vertex 0 0 0
vertex 0 10 0
vertex 10 10 0
endloop
endfacet
facet normal 0 -1 1
outer loop
vertex 0 0 0
vertex 10 0 0
vertex 5 5 8
endloop
endfacet
facet normal 1 0 1
outer loop
vertex 10 0 0
vertex 10 10 0
vertex 5 5 8
endloop
endfacet
facet normal 0 1 1
outer loop
vertex 10 10 0
vertex 0 10 0
vertex 5 5 8
endloop
endfacet
facet normal -1 0 1
outer loop
vertex 0 10 0
vertex 0 0 0
vertex 5 5 8
endloop
endfacet
endsolid pyramid
`
