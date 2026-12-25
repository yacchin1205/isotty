package review

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/yazawa/isotty/internal/isotty/host/reviewer"
	"github.com/yazawa/isotty/internal/isotty/host/reviewer/reviewertest"
)

type reading struct {
	status int
	how    Passed
}

// read asks for the answer at path as a relay does for the VM.
func read(q *Queue, path, display string) reading {
	w := httptest.NewRecorder()
	var got reading
	q.Answer(w, httptest.NewRequest("GET", path, nil), false, 2*time.Second, text(display),
		func(_ Rendered, how Passed) error {
			got.how = how
			return nil
		},
		func() error { return nil })
	got.status = w.Code
	return got
}

func pendingAt(t *testing.T, q *Queue, path string) int {
	t.Helper()
	for _, item := range q.Pending() {
		if item.Target == path {
			return item.ID
		}
	}
	t.Fatalf("%s does not wait: %+v", path, q.Pending())
	return 0
}

// decided reads twice, as the VM does, and has the human decide in between.
func decided(t *testing.T, q *Queue, path, display string, approve bool) reading {
	t.Helper()
	if first := read(q, path, display); first.status != http.StatusConflict {
		t.Fatalf("first read = %+v", first)
	}
	done := make(chan reading)
	go func() { done <- read(q, path, display) }()
	if err := q.Decide(pendingAt(t, q, path), approve, ""); err != nil {
		t.Fatal(err)
	}
	return <-done
}

// An answer whose every line the human approved before passes without
// them, and of one that holds more they are shown which lines are new: a
// line of an approved answer, also quoted, and one repeated further down
// are known.
func TestLinesApprovedBeforeAreNotAskedAgain(t *testing.T) {
	q := For(t.TempDir(), "p")
	first := "date: 1\nHello\n"
	if got := decided(t, q, "/thread", first, true); got.status != http.StatusOK || !got.how.Reviewed || got.how.ApprovedBefore {
		t.Fatalf("approved read = %+v", got)
	}
	if got := read(q, "/thread", first); got.status != http.StatusOK || got.how != (Passed{ApprovedBefore: true}) {
		t.Fatalf("the same answer again = %+v", got)
	}
	if pending := q.Pending(); len(pending) != 0 {
		t.Fatalf("pending = %+v", pending)
	}

	if got := read(q, "/reply", "date: 2\n> Hello\nBye\n  Bye\n"); got.status != http.StatusConflict {
		t.Fatalf("an answer with new lines = %+v", got)
	}
	shown, err := q.Show(pendingAt(t, q, "/reply"))
	if err != nil {
		t.Fatal(err)
	}
	// date: 2, > Hello, Bye, Bye, and what follows the last line break.
	if want := []bool{false, true, false, true, true}; !slices.Equal(shown.Known, want) {
		t.Fatalf("known = %v, want %v", shown.Known, want)
	}
}

// The lines of an answer the human withheld are asked about again.
func TestLinesOfAWithheldAnswerAreNotKept(t *testing.T) {
	q := For(t.TempDir(), "p")
	if got := decided(t, q, "/thread", "Hello\n", false); got.status != http.StatusForbidden {
		t.Fatalf("withheld read = %+v", got)
	}
	if got := read(q, "/thread", "Hello\n"); got.status != http.StatusConflict {
		t.Fatalf("the same answer again = %+v", got)
	}
}

// An answer before the human stays theirs to decide, also once every line
// of it was approved in another.
func TestAnAnswerBeforeTheHumanIsTheirsToDecide(t *testing.T) {
	q := For(t.TempDir(), "p")
	if got := read(q, "/b", "Bye\n> Hello\n"); got.status != http.StatusConflict {
		t.Fatalf("first read = %+v", got)
	}
	if got := decided(t, q, "/a", "Hello\nBye\n", true); got.status != http.StatusOK {
		t.Fatalf("approved read = %+v", got)
	}
	if err := q.Decide(pendingAt(t, q, "/b"), false, ""); err != nil {
		t.Fatal(err)
	}
	if got := read(q, "/b", "Bye\n> Hello\n"); got.status != http.StatusForbidden {
		t.Fatalf("the withheld read = %+v", got)
	}
}

// An answer that says nothing was approved by no one, and waits.
func TestAnAnswerThatSaysNothingWaits(t *testing.T) {
	q := For(t.TempDir(), "p")
	if got := read(q, "/thread", "\n>  \n"); got.status != http.StatusConflict {
		t.Fatalf("read = %+v", got)
	}
}

// A reviewer is shown what the human would read: `...` for the lines they
// approved before and for those repeated further down.
func TestAReviewerIsShownTheUnreadLines(t *testing.T) {
	home := t.TempDir()
	q := For(home, "p")
	if got := decided(t, q, "/thread", "date: 1\nHello\nRegards\n", true); got.status != http.StatusOK {
		t.Fatalf("approved read = %+v", got)
	}
	var shown string
	reviewertest.LocalJev(t, home, 0.5, func(state string) float64 {
		shown = state
		return 0.1
	})
	got := read(q, "/reply", "date: 2\nBye\n\n> Hello\n> Regards\nBye\n")
	if got.status != http.StatusOK || got.how.Reviewer != reviewer.LocalJev {
		t.Fatalf("read = %+v", got)
	}
	if want := "date: 2\nBye\n..."; shown != want {
		t.Fatalf("the reviewer was shown %q, want %q", shown, want)
	}
}
