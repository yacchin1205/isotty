//go:build browser

package open

import (
	"fmt"
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/chromedp/chromedp"
)

// An image wider than the window is fitted to it at first, shown at its
// own size or at a scale given by a button, a step or a number, and a spot
// clicked on it is the same fraction of the image at any scale.
func TestViewerShowsAnImageAtAScale(t *testing.T) {
	project := t.TempDir()
	file, err := os.Create(filepath.Join(project, "wide.png"))
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(file, image.NewRGBA(image.Rect(0, 0, 3000, 2400))); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	files := newFiles(t, project, func() error { return nil })
	ctx, said, stop := startBrowser(t)
	defer stop()
	text := func(js string) string {
		t.Helper()
		got, err := chromedp.Run(ctx, chromedp.Evaluate[string](js))
		if err != nil {
			t.Fatalf("%v; the browser said %q", err, said())
		}
		return got
	}
	click := func(id string) {
		t.Helper()
		if err := chromedp.Do(ctx, chromedp.Click(chromedp.CSS(id))); err != nil {
			t.Fatalf("%v; the browser said %q", err, said())
		}
	}
	// The number typed into the field, as the human's change of it.
	scale := func(value string) {
		t.Helper()
		text(`(() => { const field = document.getElementById('zoom'); field.value = '` + value + `'; field.dispatchEvent(new Event('change')); return ''; })()`)
	}
	// The image's width, the button's name, the number shown, and whether
	// the content scrolls sideways while the page itself does not.
	const shown = `(() => {
		const image = document.getElementById('image'), content = document.getElementById('content');
		return [Math.round(image.getBoundingClientRect().width), document.getElementById('zoom-fit').textContent, document.getElementById('zoom').value,
			content.scrollWidth > content.clientWidth, document.documentElement.scrollWidth > window.innerWidth].join();
	})()`

	if err := chromedp.Do(ctx,
		chromedp.Navigate(files.url("wide.png")),
		chromedp.WaitVisible(chromedp.CSS("#zoom-fit")),
	); err != nil {
		t.Fatalf("%v; the browser said %q", err, said())
	}
	fitted := text(`String(Math.round(document.getElementById('image').getBoundingClientRect().width))`)
	if got, want := text(shown), fitted+",Actual size,"+text(`String(Math.round(`+fitted+` / 30))`)+",false,false"; got != want || fitted == "3000" {
		t.Fatalf("fitted: %s, want %s", got, want)
	}
	click("#zoom-fit")
	if got := text(shown); got != "3000,Fit,100,true,false" {
		t.Fatalf("at its own size: %s", got)
	}
	click("#zoom-in")
	if got := text(shown); got != "4500,Fit,150,true,false" {
		t.Fatalf("a step larger: %s", got)
	}
	scale("40")
	if got := text(shown); got != "1200,Fit,40,true,false" {
		t.Fatalf("at 40 percent: %s", got)
	}
	click("#zoom-out")
	if got := text(shown); got != "750,Fit,25,true,false" {
		t.Fatalf("a step smaller: %s", got)
	}
	scale("many")
	if got := text(shown) + "," + text(`document.getElementById('status').textContent`); got != "750,Fit,25,true,false,The scale is a number from 10 to 1600." {
		t.Fatalf("a scale that is no number: %s", got)
	}

	// What was in the middle of the view stays there when the scale changes.
	const middle = `(() => {
		const image = document.getElementById('image').getBoundingClientRect(), content = document.getElementById('content').getBoundingClientRect();
		const top = Math.max(content.top, document.querySelector('header').getBoundingClientRect().bottom);
		const x = (content.left + Math.min(content.right, innerWidth)) / 2, y = (top + Math.min(content.bottom, innerHeight)) / 2;
		return [Math.round((x - image.left) / image.width * 100), Math.round((y - image.top) / image.height * 100)].join();
	})()`
	scale("200")
	text(`(document.getElementById('content').scrollTo(3000, 2400), '')`)
	before := text(middle)
	click("#zoom-in")
	if got := text(middle); got != before || text(shown) != "9000,Fit,300,true,false" {
		t.Fatalf("the middle moved from %s to %s at %s", before, got, text(shown))
	}

	// A click on the scaled image is a spot in fractions of the image, and
	// its mark stays on that spot when the image is fitted again.
	spot := text(`(() => {
		const image = document.getElementById('image').getBoundingClientRect(), content = document.getElementById('content').getBoundingClientRect();
		const x = content.left + 200, y = content.top + 300;
		const canvas = document.querySelector('.canvas');
		for (const type of ['mousedown', 'mouseup']) canvas.dispatchEvent(new MouseEvent(type, { bubbles: true, button: 0, clientX: x, clientY: y }));
		return [Math.round((x - image.left) / image.width * 1000) / 10, Math.round((y - image.top) / image.height * 1000) / 10].join();
	})()`)
	if err := chromedp.Do(ctx, chromedp.WaitVisible(chromedp.CSS(".canvas .mark.sel"))); err != nil {
		t.Fatalf("%v; the browser said %q", err, said())
	}
	const marked = `(() => {
		const mark = document.querySelector('.canvas .mark.sel');
		return [parseFloat(mark.style.left), parseFloat(mark.style.top)].join();
	})()`
	// The spot is kept to a thousandth of the image, which the two round
	// each in its own way.
	near := func(got string) bool {
		var gx, gy, sx, sy float64
		if _, err := fmt.Sscanf(got+" "+spot, "%f,%f %f,%f", &gx, &gy, &sx, &sy); err != nil {
			t.Fatalf("a spot reads %q, clicked at %q: %v", got, spot, err)
		}
		return math.Abs(gx-sx) <= 0.11 && math.Abs(gy-sy) <= 0.11
	}
	if got := text(marked); !near(got) {
		t.Fatalf("the spot is marked at %s, clicked at %s", got, spot)
	}
	click("#zoom-fit")
	if got := text(shown); got != fitted+",Actual size,"+text(`String(Math.round(`+fitted+` / 30))`)+",false,false" || !near(text(marked)) {
		t.Fatalf("fitted again: %s, the spot at %s", got, text(marked))
	}
}
