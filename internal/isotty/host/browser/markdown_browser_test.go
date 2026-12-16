//go:build browser

package browser

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// A Markdown page turns into its source and back by a button, at the place
// that was read; what is selected over lines of the source is copied as
// those lines; and a comment made on a line of the source is marked on the
// page's block as well.
func TestViewerShowsTheSourceOfAMarkdownPage(t *testing.T) {
	lines := []string{"# Report", "", "- one **bold**", "  - two <b>", "", "| a | b |", "|---|---|", "| 1 | 2 |", ""}
	for i := range 80 {
		lines = append(lines, fmt.Sprintf("Paragraph %d.", i), "")
	}
	project := t.TempDir()
	if err := os.WriteFile(filepath.Join(project, "report.md"), []byte(strings.Join(lines, "\n")), 0o644); err != nil {
		t.Fatal(err)
	}
	files := newFiles(t, project, func() error { return nil })
	ctx, said, stop := startBrowser(t)
	text := func(js string) string {
		t.Helper()
		got, err := chromedp.Run(ctx, chromedp.Evaluate[string](js))
		if err != nil {
			t.Fatalf("%v; the browser said %q", err, said())
		}
		return got
	}
	toggle := func() {
		t.Helper()
		if err := chromedp.Do(ctx, chromedp.Click(chromedp.CSS("#as-source"))); err != nil {
			t.Fatal(err)
		}
	}
	const shown = `[page.checkVisibility(), source.checkVisibility(), document.getElementById('as-source').textContent].join()`

	if err := chromedp.Do(ctx,
		chromedp.Navigate(files.url("report.md")),
		chromedp.WaitVisible(chromedp.CSS("#as-source")),
	); err != nil {
		t.Fatalf("%v; the browser said %q", err, said())
	}
	if got := text(shown); got != "true,false,Source" {
		t.Fatalf("at first: %s", got)
	}
	toggle()
	if got := text(shown); got != "false,true,Page" {
		t.Fatalf("as source: %s", got)
	}

	// From inside line 3 into line 8, over the empty line between; the
	// copy is the browser's own, which the page answers.
	got := text(`(() => {
		const cell = (n) => document.querySelector('#source td.n[data-line="' + n + '"]').nextSibling.firstChild;
		getSelection().setBaseAndExtent(cell(3), 2, cell(8), 5);
		let copied = 'no copy event';
		window.addEventListener('copy', (e) => { copied = e.clipboardData.getData('text/plain'); }, { once: true });
		document.execCommand('copy');
		getSelection().removeAllRanges();
		return copied;
	})()`)
	if want := "one **bold**\n  - two <b>\n\n| a | b |\n|---|---|\n| 1 |"; got != want {
		t.Errorf("copied %q, want %q", got, want)
	}

	// The place read is kept, both ways.
	const first = `(() => {
		const top = document.querySelector('header').getBoundingClientRect().bottom;
		for (const el of document.querySelectorAll(source.hidden ? '#page .block' : '#source tr')) {
			if (el.getBoundingClientRect().bottom > top + 1) return (source.hidden ? el : el.lastChild).textContent.trim();
		}
	})()`
	text(`(document.querySelector('#source td.n[data-line="90"]').scrollIntoView(), '')`)
	text(`(scrollBy(0, -document.querySelector('header').offsetHeight), '')`)
	before := text(first)
	if before != "Paragraph 40." {
		t.Fatalf("the source is at %q", before)
	}
	toggle()
	if got := text(first); got != before {
		t.Errorf("the page is at %q, the source was at %q", got, before)
	}
	toggle()
	if got := text(first); got != before {
		t.Errorf("the source is at %q, the page was at %q", got, before)
	}

	// A comment on a line of the source.
	if err := chromedp.Do(ctx,
		chromedp.Click(chromedp.CSS(`#source td.n[data-line="90"]`)),
		chromedp.WaitVisible(chromedp.CSS(`#composer textarea`)),
		chromedp.SendKeys(chromedp.CSS(`#composer textarea`), "which?"),
		chromedp.Click(chromedp.CSS(`#composer .save`)),
		chromedp.WaitNotPresent(chromedp.CSS(`#composer`)),
		chromedp.WaitVisible(chromedp.CSS(`#source td.n.has`)),
		chromedp.Sleep(200*time.Millisecond),
	); err != nil {
		t.Fatalf("%v; the browser said %q", err, said())
	}
	if got := text(`document.querySelector('#list .where').textContent.split(' · ')[0] + '|' + document.querySelector('#page .has').textContent.trim()`); got != "line 90|Paragraph 40." {
		t.Errorf("the comment is %q", got)
	}
	// Its place is found on the page too.
	toggle()
	if got := text(`(() => { document.querySelector('#list .where').click(); return document.querySelector('.focus').closest('#page') ? 'page' : 'source'; })()`); got != "page" {
		t.Errorf("the comment leads to the %s, which is hidden", got)
	}
	stop()
	for _, complaint := range said() {
		t.Errorf("the browser said %s", complaint)
	}
}

// What is selected over lines of a text file is copied as those lines, the
// empty ones, which the browser's own copy leaves out, included.
func TestViewerCopiesTheLinesOfAText(t *testing.T) {
	project := t.TempDir()
	if err := os.WriteFile(filepath.Join(project, "notes.txt"), []byte("first line\n\n\n\tindented <b>\nlast line\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	files := newFiles(t, project, func() error { return nil })
	ctx, said, stop := startBrowser(t)
	if err := chromedp.Do(ctx,
		chromedp.Navigate(files.url("notes.txt")),
		chromedp.WaitVisible(chromedp.CSS("table.text")),
		// The browser lets a script copy only after the human's click.
		chromedp.Click(chromedp.CSS("header .path")),
	); err != nil {
		t.Fatalf("%v; the browser said %q", err, said())
	}
	got, err := chromedp.Run(ctx, chromedp.Evaluate[string](`(() => {
		const cell = (n) => document.querySelector('td.n[data-line="' + n + '"]').nextSibling.firstChild;
		getSelection().setBaseAndExtent(cell(1), 6, cell(5), 4);
		let copied = 'no copy event';
		window.addEventListener('copy', (e) => { copied = e.clipboardData.getData('text/plain'); }, { once: true });
		document.execCommand('copy');
		return copied;
	})()`))
	if err != nil {
		t.Fatal(err)
	}
	if want := "line\n\n\n\tindented <b>\nlast"; got != want {
		t.Errorf("copied %q, want %q", got, want)
	}
	stop()
	for _, complaint := range said() {
		t.Errorf("the browser said %s", complaint)
	}
}
