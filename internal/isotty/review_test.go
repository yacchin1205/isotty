package isotty

import (
	"bufio"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/yazawa/isotty/internal/isotty/host/review"
)

type fakeReviewer struct {
	hidden  []string
	decided map[int]bool
	answers []string
	ask     string
}

func (f *fakeReviewer) show(id int) (review.Rendered, error) {
	text := "差出人: Person-1a2b3c\n本文: ヤザワです。"
	for _, w := range f.hidden {
		text = strings.ReplaceAll(text, w, "[hidden]")
	}
	return review.Rendered{Display: text, Ask: f.ask}, nil
}

func (f *fakeReviewer) hide(word string) error {
	f.hidden = append(f.hidden, word)
	return nil
}

func (f *fakeReviewer) decide(id int, approve bool, answer string) error {
	f.decided[id] = approve
	f.answers = append(f.answers, answer)
	return nil
}

func TestReviewHidesThenApprovesAndWithholds(t *testing.T) {
	f := &fakeReviewer{decided: map[int]bool{}}
	// :ヤザワ Enter hides a word, a approves the first, r withholds the
	// second, and the third is left waiting by q.
	keys := ":ヤザワ\rjar" + "q"
	p := &pager{keys: bufio.NewReader(strings.NewReader(keys)), out: io.Discard, size: func() (int, int) { return 40, 10 }}
	pending := []review.Summary{{ID: 1}, {ID: 2}, {ID: 3}}
	summary, err := reviewAll(f, p, pending)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.hidden) != 1 || f.hidden[0] != "ヤザワ" {
		t.Fatalf("hidden = %v", f.hidden)
	}
	if approve, ok := f.decided[1]; !ok || !approve {
		t.Fatalf("decided = %v", f.decided)
	}
	if approve, ok := f.decided[2]; !ok || approve {
		t.Fatalf("decided = %v", f.decided)
	}
	if _, ok := f.decided[3]; ok {
		t.Fatalf("decided = %v", f.decided)
	}
	if summary != "Approved 1, withheld 1, left 1 waiting." {
		t.Fatalf("summary = %q", summary)
	}
}

func TestPromptCancelsOnEscape(t *testing.T) {
	f := &fakeReviewer{decided: map[int]bool{}}
	// The terminal sends Escape alone, then q, as two keystrokes.
	keys := &keystrokes{":ヤザ", "\x1b", "q"}
	p := &pager{keys: bufio.NewReader(keys), out: io.Discard, size: func() (int, int) { return 40, 10 }}
	if _, err := reviewAll(f, p, []review.Summary{{ID: 1}}); err != nil {
		t.Fatal(err)
	}
	if len(f.hidden) != 0 || len(f.decided) != 0 {
		t.Fatalf("hidden = %v, decided = %v", f.hidden, f.decided)
	}
}

func TestLayoutWrapsWideCharactersAndKeepsMarks(t *testing.T) {
	rows := layout("あいうえおかきくけこ [name] x", 10)
	if len(rows) < 3 || rows[0].String() != "あいうえお" {
		t.Fatalf("rows = %q", rows)
	}
	var marked string
	for _, r := range rows {
		for i, m := range r.mark {
			if m {
				marked += string(r.runes[i])
			}
		}
	}
	if marked != "[name]" {
		t.Fatalf("marked = %q", marked)
	}
}

// A run of known lines is one dim row until the human opens it; a known
// line alone is shown, dim.
func TestKnownLinesAreFolded(t *testing.T) {
	text := "new\n> old 1\n> old 2\n\nnew 2\nold 3\nnew 3\n"
	known := []bool{false, true, true, true, false, true, false, true}
	shown := func(open bool) (texts []string, dim []bool) {
		for _, r := range fold(text, known, open, 80) {
			texts = append(texts, r.String())
			dim = append(dim, r.dim)
		}
		return texts, dim
	}
	texts, dim := shown(false)
	if want := []string{"new", "--- 3 lines approved before or shown above; o shows them ---", "new 2", "old 3", "new 3"}; !slices.Equal(texts, want) {
		t.Fatalf("folded = %q", texts)
	}
	if want := []bool{false, true, false, true, false}; !slices.Equal(dim, want) {
		t.Fatalf("dim = %v", dim)
	}
	texts, dim = shown(true)
	if want := []string{"new", "> old 1", "> old 2", "", "new 2", "old 3", "new 3"}; !slices.Equal(texts, want) {
		t.Fatalf("open = %q", texts)
	}
	if want := []bool{false, true, true, true, false, true, false}; !slices.Equal(dim, want) {
		t.Fatalf("dim = %v", dim)
	}
}

// A search finds a word in the folded lines too, and opens them.
func TestSearchReachesFoldedLines(t *testing.T) {
	p := &pager{keys: bufio.NewReader(strings.NewReader("/kimura\rq")), out: io.Discard, size: func() (int, int) { return 40, 3 }}
	_, _, top, err := p.show("", "a\nsigned Kimura\nregards\nb\n", []bool{false, true, true, false}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if top != 1 || !p.open {
		t.Fatalf("top = %d, open = %v", top, p.open)
	}
}

func TestVisibleShowsWhatATerminalWouldActOn(t *testing.T) {
	got := visible("a\x1b[2Jb\x07c\u009bd\u202ee\x7f")
	if got != "a\u241b[2Jb\u2407c<U+009B>d<U+202E>e\u2421" {
		t.Fatalf("visible = %q", got)
	}
	for _, r := range layout("件名\x1b]52;c;aGk=\x07", 40)[0].runes {
		if r < 0x20 || r == 0x7f || r >= 0x80 && r <= 0x9f {
			t.Fatalf("a control character reaches the screen: %q", r)
		}
	}
}

func TestTerminalAnswersAreNotTakenForKeys(t *testing.T) {
	f := &fakeReviewer{decided: map[int]bool{}}
	// A DCS answer that holds an r, an OSC answer that holds an a, an arrow,
	// then q: nothing is decided.
	keys := "\x1bP1$r0m\x1b\\" + "\x1b]11;rgb:0/0/a\x07" + "\x1b[B" + "q"
	p := &pager{keys: bufio.NewReader(strings.NewReader(keys)), out: io.Discard, size: func() (int, int) { return 40, 10 }}
	if _, err := reviewAll(f, p, []review.Summary{{ID: 1}}); err != nil {
		t.Fatal(err)
	}
	if len(f.decided) != 0 {
		t.Fatalf("decided = %v", f.decided)
	}
}

// keystrokes hands the pager one write of the terminal per read, as a
// terminal does.
type keystrokes []string

func (k *keystrokes) Read(b []byte) (int, error) {
	if len(*k) == 0 {
		return 0, io.EOF
	}
	n := copy(b, (*k)[0])
	(*k)[0] = (*k)[0][n:]
	if (*k)[0] == "" {
		*k = (*k)[1:]
	}
	return n, nil
}

func TestReviewAsksThePortOfAForward(t *testing.T) {
	f := &fakeReviewer{decided: map[int]bool{}, ask: review.AskPort}
	// a, then a word that is no port, a port in use, Escape back to the
	// request; a again, and a free port.
	keys := "a" + "x\r" + "80\r" + "\x1b" + "a" + "18888\r"
	p := &pager{keys: bufio.NewReader(strings.NewReader(keys)), out: io.Discard, size: func() (int, int) { return 40, 10 }}
	free := func(port int) error {
		if port == 80 {
			return errors.New("in use")
		}
		return nil
	}
	summary, err := reviewAllWith(f, p, []review.Summary{{ID: 1}}, free)
	if err != nil {
		t.Fatal(err)
	}
	if !f.decided[1] || len(f.answers) != 1 || f.answers[0] != "18888" || summary != "Approved 1, withheld 0, left 0 waiting." {
		t.Fatalf("decided = %v, answers = %q, summary = %q", f.decided, f.answers, summary)
	}
}
