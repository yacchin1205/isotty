//go:build browser

package open

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// The agent rewrites a file and shows it again: the human sees the file
// as it is now, not as the browser had it from the time before.
func TestAFileShownAgainIsTheFileAsItIsNow(t *testing.T) {
	project := t.TempDir()
	figure := func(width int) []byte {
		return []byte(fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="20"><rect width="%d" height="20"/></svg>`, width, width))
	}
	path := filepath.Join(project, "figure.svg")
	if err := os.WriteFile(path, figure(40), 0o644); err != nil {
		t.Fatal(err)
	}
	// Not a file written just now: with one, the test passes without the
	// server's telling the browser to ask.
	hoursAgo := time.Now().Add(-10 * time.Hour)
	if err := os.Chtimes(path, hoursAgo, hoursAgo); err != nil {
		t.Fatal(err)
	}
	files := newFiles(t, project, func() error { return nil })
	ctx, said, stop := startBrowser(t)
	defer stop()
	width := `document.querySelector('img[alt="figure.svg"]')?.naturalWidth`

	if err := chromedp.Do(ctx, chromedp.Navigate(files.url("figure.svg")), until(width+` === 40`)); err != nil {
		t.Fatalf("%v; the browser said %q", err, said())
	}
	if err := os.WriteFile(path, figure(60), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := chromedp.Do(ctx, chromedp.Navigate(files.url("figure.svg")), until(`document.querySelector('img[alt="figure.svg"]')?.complete === true`)); err != nil {
		t.Fatalf("%v; the browser said %q", err, said())
	}
	time.Sleep(500 * time.Millisecond)
	shown, err := chromedp.Run(ctx, chromedp.Evaluate[int](width))
	if err != nil {
		t.Fatal(err)
	}
	if shown != 60 {
		t.Fatalf("the figure is shown %d wide, as it was, and is 60 wide now", shown)
	}
}
