//go:build browser

package open

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/chromedp/chromedp"
)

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

// A PDF is drawn in the viewer under its policy, and an area dragged over
// a page takes a comment that names the page and quotes the text in it,
// a Japanese text whose font the PDF does not embed included, which is
// drawn with a Japanese font of the machine's.
//
// It runs a real browser: `go test -tags browser` with ISOTTY_TEST_CHROME
// set to Chrome or its headless shell.
func TestViewerDrawsAPDFAndQuotesTheTextUnderAnArea(t *testing.T) {
	project := t.TempDir()
	writePDF(t, filepath.Join(project, "report.pdf"), 40, "Hello PDF", "日本語の報告")
	files := newFiles(t, project, func() error { return nil })

	ctx, said, stop := startBrowser(t)
	if err := chromedp.Do(ctx,
		chromedp.Navigate(files.url("report.pdf")),
		chromedp.WaitVisible(chromedp.CSS(`.canvas.page.drawn[data-page="1"] canvas`)),
		chromedp.Sleep(500*time.Millisecond),
	); err != nil {
		t.Fatalf("the PDF was not drawn: %v; the browser said %q", err, said())
	}
	// The text is drawn: the page's pixels where the lines are are not all
	// white.
	inked, err := chromedp.Run(ctx, chromedp.Evaluate[[]bool](`(() => {
		const c = document.querySelector('.canvas.page[data-page="1"] canvas');
		const g = c.getContext('2d');
		const ink = (y0, y1) => { const d = g.getImageData(c.width * .1, c.height * y0, c.width * .5, c.height * (y1 - y0)).data; for (let i = 0; i < d.length; i += 4) if (d[i] < 128) return true; return false; };
		return [ink(.08, .125), ink(.205, .25)];
	})()`))
	if err != nil {
		t.Fatal(err)
	}
	if !inked[0] || !inked[1] {
		t.Errorf("lines drawn (Latin, Japanese): %v", inked)
	}
	box, err := chromedp.Run(ctx, chromedp.Evaluate[[]float64](`(() => { const r = document.querySelector('.canvas.page[data-page="1"] canvas').getBoundingClientRect(); return [r.left, r.top, r.width, r.height]; })()`))
	if err != nil {
		t.Fatal(err)
	}

	drag := func(x0, y0, x1, y1 float64, body string) {
		t.Helper()
		at := func(fx, fy float64) (float64, float64) { return box[0] + fx*box[2], box[1] + fy*box[3] }
		ax, ay := at(x0, y0)
		bx, by := at(x1, y1)
		err := chromedp.Do(ctx,
			chromedp.MouseEvent(chromedp.MousePressed, ax, ay, chromedp.ButtonLeft, chromedp.ClickCount(1)),
			chromedp.MouseEvent(chromedp.MouseMoved, bx, by, chromedp.ButtonLeft),
			chromedp.MouseEvent(chromedp.MouseReleased, bx, by, chromedp.ButtonLeft, chromedp.ClickCount(1)),
			chromedp.WaitVisible(chromedp.CSS(`#composer textarea`)),
			chromedp.SendKeys(chromedp.CSS(`#composer textarea`), body),
			chromedp.Click(chromedp.CSS(`#composer .save`)),
			chromedp.WaitNotPresent(chromedp.CSS(`#composer`)),
		)
		if err != nil {
			t.Fatal(err)
		}
	}
	drag(0.08, 0.06, 0.6, 0.135, "latin")
	drag(0.08, 0.19, 0.6, 0.26, "japanese")

	// A page far down is drawn when it is scrolled to, not before.
	far, err := chromedp.Run(ctx, chromedp.Evaluate[bool](`document.querySelector('.canvas.page[data-page="40"]').classList.contains('drawn')`))
	if err != nil {
		t.Fatal(err)
	}
	if far {
		t.Error("page 40 was drawn before it was scrolled to")
	}
	if err := chromedp.Do(ctx,
		chromedp.ScrollIntoView(chromedp.CSS(`.canvas.page[data-page="40"]`)),
		chromedp.WaitVisible(chromedp.CSS(`.canvas.page.drawn[data-page="40"]`)),
	); err != nil {
		t.Fatalf("page 40 was not drawn when scrolled to: %v; the browser said %q", err, said())
	}

	// The toolbar moves to the first, the previous, the next, the last and
	// a typed page, and says which page is shown.
	shown := func(want string) {
		t.Helper()
		expr := fmt.Sprintf(`document.getElementById('page-no').value === %q && document.querySelector('.canvas.page[data-page="%s"]').getBoundingClientRect().top < window.innerHeight / 2`, want, want)
		if _, err := chromedp.Run(ctx, chromedp.Poll[bool](expr, chromedp.WithPollingTimeout(5*time.Second))); err != nil {
			number, _ := chromedp.Run(ctx, chromedp.Value(chromedp.ID("page-no")))
			t.Fatalf("page %s is not shown: %v; the toolbar says %q", want, err, number)
		}
	}
	// chromedp's SetValue takes an empty value for a failure.
	clear := func(id string) chromedp.Action[chromedp.Void] {
		return chromedp.Evaluate[chromedp.Void](fmt.Sprintf(`document.getElementById(%q).value = ''`, id))
	}
	shown("40")
	for _, step := range []struct {
		do   chromedp.Action[chromedp.Void]
		want string
	}{
		{chromedp.Click(chromedp.CSS(`#pdf-bar [data-go="first"]`)), "1"},
		{chromedp.Click(chromedp.CSS(`#pdf-bar [data-go="next"]`)), "2"},
		{chromedp.Click(chromedp.CSS(`#pdf-bar [data-go="next"]`)), "3"},
		{chromedp.Click(chromedp.CSS(`#pdf-bar [data-go="prev"]`)), "2"},
		{chromedp.Click(chromedp.CSS(`#pdf-bar [data-go="last"]`)), "40"},
		{chromedp.Steps(chromedp.Click(chromedp.ID("page-no")), clear("page-no"), chromedp.SendKeys(chromedp.ID("page-no"), "17\r")), "17"},
	} {
		if err := chromedp.Do(ctx, step.do); err != nil {
			t.Fatal(err)
		}
		shown(step.want)
	}
	if text, err := chromedp.Run(ctx, chromedp.Text(chromedp.ID("page-count"))); err != nil || text != "40" {
		t.Fatalf("page count %q, %v", text, err)
	}

	// A search finds the text on every page, case aside, from the page
	// shown on; Enter goes to the next match, Shift+Enter back.
	matched := func(count, page string) {
		t.Helper()
		expr := fmt.Sprintf(`document.getElementById('find-count').textContent === %q && !!document.querySelector('.canvas.page[data-page="%s"] .hit.current')`, count, page)
		if _, err := chromedp.Run(ctx, chromedp.Poll[bool](expr, chromedp.WithPollingTimeout(10*time.Second))); err != nil {
			text, _ := chromedp.Run(ctx, chromedp.Text(chromedp.ID("find-count")))
			t.Fatalf("want match %s on page %s: %v; the toolbar says %q", count, page, err, text)
		}
		shown(page)
	}
	if err := chromedp.Do(ctx, chromedp.SendKeys(chromedp.ID("find"), "日本語\r")); err != nil {
		t.Fatal(err)
	}
	matched("17 / 40", "17")
	if err := chromedp.Do(ctx, chromedp.SendKeys(chromedp.ID("find"), "\r")); err != nil {
		t.Fatal(err)
	}
	matched("18 / 40", "18")
	if err := chromedp.Do(ctx, chromedp.Click(chromedp.ID("find-prev")), chromedp.Click(chromedp.ID("find-prev"))); err != nil {
		t.Fatal(err)
	}
	matched("16 / 40", "16")
	// Each match is marked where its text is: on the Japanese line.
	hit, err := chromedp.Run(ctx, chromedp.Evaluate[[]float64](`(() => { const h = document.querySelector('.canvas.page[data-page="16"] .hit.current'); return [parseFloat(h.style.left), parseFloat(h.style.top)]; })()`))
	if err != nil {
		t.Fatal(err)
	}
	if hit[0] < 10 || hit[0] > 14 || hit[1] < 20 || hit[1] > 25 {
		t.Errorf("the match on page 16 is marked at (%.1f%%, %.1f%%), not on the Japanese line", hit[0], hit[1])
	}
	if err := chromedp.Do(ctx, clear("find"), chromedp.SendKeys(chromedp.ID("find"), "HELLO pdf\r")); err != nil {
		t.Fatal(err)
	}
	matched("16 / 40", "16")
	if err := chromedp.Do(ctx, clear("find"), chromedp.SendKeys(chromedp.ID("find"), "nowhere\r")); err != nil {
		t.Fatal(err)
	}
	if _, err := chromedp.Run(ctx, chromedp.Poll[bool](`document.getElementById('find-count').textContent === 'No match' && !document.querySelector('.hit')`, chromedp.WithPollingTimeout(10*time.Second))); err != nil {
		t.Fatalf("a search for what is nowhere: %v", err)
	}

	comments := map[string]Anchor{}
	deadline := time.Now().Add(5 * time.Second)
	for len(comments) < 2 && time.Now().Before(deadline) {
		comments = map[string]Anchor{}
		if f, err := os.Open(filepath.Join(project, ".isotty", "reviews", "report.pdf.jsonl")); err == nil {
			lines := bufio.NewScanner(f)
			for lines.Scan() {
				var c Comment
				if json.Unmarshal(lines.Bytes(), &c) == nil {
					comments[c.Body] = c.Anchor
				}
			}
			f.Close()
		}
		time.Sleep(100 * time.Millisecond)
	}
	for body, quote := range map[string]string{"latin": "Hello PDF", "japanese": "日本語の報告"} {
		a, ok := comments[body]
		if !ok || a.Page == nil || *a.Page != 1 || len(a.Rect) != 4 || a.Quote != quote {
			t.Errorf("%s: %+v (page %v), want page 1, a rectangle and %q", body, a, a.Page, quote)
		}
	}
	// The page has had time to report what went wrong.
	if err := chromedp.Do(ctx, chromedp.Sleep(300*time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	stop()
	for _, complaint := range said() {
		t.Errorf("the browser said %s", complaint)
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
	allocator, cancel := chromedp.NewExecAllocator(context.Background(), append(chromedp.DefaultExecAllocatorOptions[:], chromedp.ExecPath(chrome), chromedp.WindowSize(1000, 1200), chromedp.NoSandbox, chromedp.CombinedOutput(lockedWriter{&outputMu, &output}))...)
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

// A PDF's pages are shown fitted or at a scale of their own size, at
// which they are drawn anew, sharp; the page shown is followed as the
// scaled pages scroll, and what was in the middle stays there.
func TestViewerShowsAPDFAtAScale(t *testing.T) {
	project := t.TempDir()
	writePDF(t, filepath.Join(project, "report.pdf"), 5, "Hello PDF", "日本語の報告")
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
	do := func(actions ...chromedp.Action[chromedp.Void]) {
		t.Helper()
		if err := chromedp.Do(ctx, actions...); err != nil {
			t.Fatalf("%v; the browser said %q", err, said())
		}
	}
	// The first two pages' widths, the button's name, the number shown,
	// and whether the content scrolls sideways while the page itself does
	// not.
	const shown = `(() => {
		const width = (n) => Math.round(document.querySelector('.canvas.page[data-page="' + n + '"] canvas').getBoundingClientRect().width);
		const content = document.getElementById('content');
		return [width(1), width(2), document.getElementById('zoom-fit').textContent, document.getElementById('zoom').value,
			content.scrollWidth > content.clientWidth, document.documentElement.scrollWidth > window.innerWidth].join();
	})()`
	// A page is drawn with a dot of the drawing for each dot of the screen.
	const sharp = `(() => {
		const c = document.querySelector('.canvas.page.drawn[data-page="1"] canvas');
		return String(Math.abs(c.width - c.getBoundingClientRect().width * devicePixelRatio) <= 1);
	})()`
	drawn := chromedp.WaitVisible(chromedp.CSS(`.canvas.page.drawn[data-page="1"] canvas`))

	do(chromedp.Navigate(files.url("report.pdf")), drawn, chromedp.WaitVisible(chromedp.CSS("#zoom-fit")))
	fitted := text(`String(Math.round(document.querySelector('.canvas.page canvas').getBoundingClientRect().width))`)
	// A page of 612 points is 816 pixels wide at its own size.
	percent := text(`String(Math.round(` + fitted + ` / 816 * 100))`)
	if got, want := text(shown), fitted+","+fitted+",Actual size,"+percent+",false,false"; got != want || fitted == "816" {
		t.Fatalf("fitted: %s, want %s", got, want)
	}
	do(chromedp.Click(chromedp.CSS("#zoom-fit")), drawn)
	if got := text(shown); got != "816,816,Fit,100,true,false" || text(sharp) != "true" {
		t.Fatalf("at its own size: %s, sharp %s", got, text(sharp))
	}
	do(chromedp.Click(chromedp.CSS("#zoom-in")), drawn)
	if got := text(shown); got != "1020,1020,Fit,125,true,false" {
		t.Fatalf("a step larger: %s", got)
	}
	text(`(() => { const field = document.getElementById('zoom'); field.value = '300'; field.dispatchEvent(new Event('change')); return ''; })()`)
	do(drawn)
	if got := text(shown); got != "2448,2448,Fit,300,true,false" || text(sharp) != "true" {
		t.Fatalf("at 300 percent: %s, sharp %s", got, text(sharp))
	}

	// The scaled pages scroll within the content, and the toolbar follows.
	do(chromedp.Click(chromedp.CSS(`#pdf-bar [data-go="next"]`)), chromedp.Click(chromedp.CSS(`#pdf-bar [data-go="next"]`)))
	text(`(document.getElementById('content').scrollBy(700, 900), '')`)
	do(chromedp.Sleep(200 * time.Millisecond))
	if got := text(`document.getElementById('page-no').value`); got != "3" {
		t.Fatalf("after two pages on, the toolbar shows page %s", got)
	}
	// What was in the middle of the view stays there when the scale changes.
	const middle = `(() => {
		const page = document.querySelector('.canvas.page[data-page="3"]').getBoundingClientRect(), content = document.getElementById('content').getBoundingClientRect();
		const top = Math.max(content.top, document.querySelector('header').getBoundingClientRect().bottom);
		const x = (content.left + Math.min(content.right, innerWidth)) / 2, y = (top + Math.min(content.bottom, innerHeight)) / 2;
		return [Math.round((x - page.left) / page.width * 100), Math.round((y - page.top) / page.height * 100)].join();
	})()`
	before := text(middle)
	do(chromedp.Click(chromedp.CSS("#zoom-out")))
	if got := text(middle); got != before || text(`document.getElementById('zoom').value`) != "200" {
		t.Fatalf("the middle moved from %s to %s at %s", before, got, text(shown))
	}
	do(chromedp.Click(chromedp.CSS("#zoom-fit")), chromedp.Click(chromedp.CSS(`#pdf-bar [data-go="first"]`)), drawn)
	if got, want := text(shown), fitted+","+fitted+",Actual size,"+percent+",false,false"; got != want || text(sharp) != "true" {
		t.Fatalf("fitted again: %s, want %s, sharp %s", got, want, text(sharp))
	}
}
