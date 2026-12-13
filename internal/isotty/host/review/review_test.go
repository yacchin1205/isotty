package review

import (
	"context"
	"strings"
	"testing"
	"time"
)

func text(s string) Render {
	return func([]string) (Rendered, error) { return Rendered{Content: s, Display: s}, nil }
}

func shortLife(t *testing.T, life time.Duration) {
	t.Helper()
	saved := Life
	Life = life
	t.Cleanup(func() { Life = saved })
}

// An answer no read asks for any more is not left before the human, and a
// later read of the same starts anew.
func TestAnAnswerNoReadAsksForIsDropped(t *testing.T) {
	shortLife(t, 60*time.Millisecond)
	q := For(t.TempDir(), "p")
	id, fresh := q.Put("/threads", text("one"))
	if !fresh || len(q.Pending()) != 1 {
		t.Fatalf("Put = %d, %v; pending %+v", id, fresh, q.Pending())
	}
	// A read that asks again keeps it.
	time.Sleep(40 * time.Millisecond)
	if again, fresh := q.Put("/threads", text("one")); fresh || again != id {
		t.Fatalf("asked again = %d, %v", again, fresh)
	}
	time.Sleep(40 * time.Millisecond)
	if len(q.Pending()) != 1 {
		t.Fatal("dropped though a read asked for it")
	}
	time.Sleep(80 * time.Millisecond)
	if pending := q.Pending(); len(pending) != 0 {
		t.Fatalf("pending = %+v", pending)
	}
	if err := q.Decide(id, true, ""); err == nil || !strings.Contains(err.Error(), "dropped") {
		t.Fatalf("Decide on a dropped answer: %v", err)
	}
	if next, fresh := q.Put("/threads", text("two")); !fresh || next == id {
		t.Fatalf("a later read = %d, %v", next, fresh)
	}
}

// A read that waits keeps the answer, however long, and so does a decision
// until Life after it was last asked for.
func TestAnAnswerAReadWaitsForStays(t *testing.T) {
	shortLife(t, 40*time.Millisecond)
	q := For(t.TempDir(), "p")
	id, _ := q.Put("/threads", text("one"))
	done := make(chan Outcome)
	go func() {
		_, outcome, _, _ := q.Wait(context.Background(), "/threads", text("one"), 2*time.Second)
		done <- outcome
	}()
	time.Sleep(120 * time.Millisecond)
	if len(q.Pending()) != 1 {
		t.Fatal("dropped while a read waited")
	}
	if err := q.Decide(id, true, ""); err != nil {
		t.Fatal(err)
	}
	if outcome := <-done; outcome != Approved {
		t.Fatalf("outcome = %v", outcome)
	}
}
