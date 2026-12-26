// Package review holds what a filtering relay would hand the VM until the
// human has looked at it, for a project that did not approve its reads in
// advance, and keeps the words the human told it to hide. The human reads
// each answer with `isotty review`, adds words to hide while reading, and
// approves the answer or withholds it. See docs/REVIEW.md.
package review

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/yazawa/isotty/internal/isotty/host/redact"
	"github.com/yazawa/isotty/internal/isotty/host/reviewer"
)

// Rendered is an answer as the VM would receive it, and as the human reads
// it.
type Rendered struct {
	ContentType string        `json:"content_type"`
	Content     string        `json:"content"`
	Marks       []redact.Mark `json:"marks,omitempty"`
	// Display is the answer laid out for the human to read.
	Display string `json:"display"`
	// Known tells of each line of Display whether the human need not read
	// it, in an answer whose lines they approve.
	Known []bool `json:"known,omitempty"`
	// Note is what a reviewer on the host made of the answer, with the
	// Reviewer and the Score it gave.
	Note     string  `json:"note,omitempty"`
	Reviewer string  `json:"-"`
	Score    float64 `json:"-"`
	// Ask is what the human answers when approving, AskPort or none.
	Ask string `json:"ask,omitempty"`
	// Answer is what the human answered, in an approved item.
	Answer string `json:"answer,omitempty"`
}

// AskPort asks the human for a port on the host, or none for a free one.
const AskPort = "port"

// Render makes the answer with the words to hide as they are now, so that
// a word the human adds while reading takes effect at once.
type Render func(hidden []string) (Rendered, error)

// Outcome is how a wait for the human ended.
type Outcome int

const (
	// Approved: the answer may go to the VM, as it was last rendered.
	Approved Outcome = iota
	// Withheld: the human kept the answer from the VM.
	Withheld
	// Pending: the human has not decided yet; the item waits.
	Pending
)

type item struct {
	id      int
	target  string
	created time.Time
	render  Render
	done    chan struct{}
	outcome Outcome
	final   Rendered
	// readers wait for the decision now; asked is when a read last asked
	// for the answer.
	readers int
	asked   time.Time
}

// Life is how long a read waits for the human's decision, and how long an
// answer stays before the human once no read asks for it: an answer no
// one waits for is not theirs to review, and a later read of the same is
// a new one, told at once that the human is asked.
var Life = 10 * time.Minute

// prune drops what no read has asked for within Life. q.mu is held.
func (q *Queue) prune() {
	now := time.Now()
	q.items = slices.DeleteFunc(q.items, func(it *item) bool {
		return it.readers == 0 && now.Sub(it.asked) > Life
	})
}

// Summary is an item waiting for the human, as `isotty review` lists it.
type Summary struct {
	ID      int       `json:"id"`
	Target  string    `json:"target"`
	Created time.Time `json:"created"`
}

// Queue holds a project's answers until the human decides on them. It
// outlives the gateway's reloads, so that a decision reaches the VM's
// next read even after one.
type Queue struct {
	homeDir    string
	hiddenPath string
	// knownPath holds the lines of the answers the human approved, each
	// as a hash, on the host only as the words to hide are.
	knownPath string

	mu    sync.Mutex
	seq   int
	items []*item
}

var (
	registryMu sync.Mutex
	registry   = map[string]*Queue{}
)

// For returns the project's queue, one per project in the daemon.
func For(homeDir, projectHash string) *Queue {
	registryMu.Lock()
	defer registryMu.Unlock()
	path := HiddenPath(homeDir, projectHash)
	q, ok := registry[path]
	if !ok {
		q = &Queue{homeDir: homeDir, hiddenPath: path, knownPath: filepath.Join(homeDir, "projects", projectHash+".approved-lines")}
		registry[path] = q
	}
	return q
}

// waits tells whether the read at target is before the human, decided or
// not.
func (q *Queue) waits(target string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.prune()
	return slices.ContainsFunc(q.items, func(it *item) bool { return it.target == target })
}

// screen has the host's reviewers look at what the human would read of an
// answer before it waits for them. A verdict that passes sends it to the
// VM at once; any other, and a reviewer that could not judge, leave it to
// the human, and render then carries why.
func (q *Queue) screen(ctx context.Context, unread string, render Render) (reviewer.Verdict, Render) {
	verdict, err := reviewer.Screen(ctx, q.homeDir, unread)
	if err == nil && verdict.Pass {
		return verdict, render
	}
	note := reviewer.Note(verdict, err)
	if err != nil {
		// It gave no score, so the record of the read names none.
		verdict = reviewer.Verdict{}
	}
	return verdict, func(hidden []string) (Rendered, error) {
		again, err := render(hidden)
		again.Note, again.Reviewer, again.Score = note, verdict.Reviewer, verdict.Score
		return again, err
	}
}

// HiddenPath is the project's words to hide, on the host only: they are
// the very names the filter missed.
func HiddenPath(homeDir, projectHash string) string {
	return filepath.Join(homeDir, "projects", projectHash+".hidden-words")
}

// Hidden reads the words to hide, one per line.
func (q *Queue) Hidden() ([]string, error) {
	return LoadHidden(q.hiddenPath)
}

func LoadHidden(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	var words []string
	for _, line := range strings.Split(string(data), "\n") {
		if word := strings.TrimSpace(line); word != "" {
			words = append(words, word)
		}
	}
	return words, nil
}

// ValidateWord accepts a word to hide: something to find in text, on one
// line.
func ValidateWord(word string) error {
	if strings.TrimSpace(word) == "" {
		return errors.New("the word to hide is empty")
	}
	if strings.IndexFunc(word, unicode.IsControl) >= 0 {
		return errors.New("the word to hide holds a control character")
	}
	return nil
}

// Hide adds a word to hide in every answer from now on.
func (q *Queue) Hide(word string) error {
	word = strings.TrimSpace(word)
	if err := ValidateWord(word); err != nil {
		return err
	}
	words, err := q.Hidden()
	if err != nil {
		return err
	}
	if slices.Contains(words, word) {
		return nil
	}
	words = append(words, word)
	if err := os.MkdirAll(filepath.Dir(q.hiddenPath), 0o755); err != nil {
		return fmt.Errorf("create %s: %w", filepath.Dir(q.hiddenPath), err)
	}
	return os.WriteFile(q.hiddenPath, []byte(strings.Join(words, "\n")+"\n"), 0o600)
}

// Put puts the answer to the read at target before the human, unless the
// same read is there already, decided or not. fresh tells that it was not:
// the reader has yet to learn that the human is asked.
func (q *Queue) Put(target string, render Render) (id int, fresh bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	it, fresh := q.ask(target, render)
	return it.id, fresh
}

// Wait puts the answer to the read at target before the human, or joins
// the item already there for the same read, and waits up to timeout for
// the decision. An approved answer is rendered once more as it is
// delivered. A decision reaches one read; the next read of the same
// target waits for the human again.
func (q *Queue) Wait(ctx context.Context, target string, render Render, timeout time.Duration) (Rendered, Outcome, int, error) {
	q.mu.Lock()
	it, _ := q.ask(target, render)
	it.readers++
	q.mu.Unlock()

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	decided := false
	select {
	case <-it.done:
		decided = true
	case <-timer.C:
	case <-ctx.Done():
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	it.readers--
	it.asked = time.Now()
	if !decided {
		return Rendered{}, Pending, it.id, nil
	}
	q.remove(it)
	return it.final, it.outcome, it.id, nil
}

// ask returns the item for the read at target, a new one when none is
// there, and notes that a read asked for it now. q.mu is held.
func (q *Queue) ask(target string, render Render) (*item, bool) {
	q.prune()
	now := time.Now()
	for _, existing := range q.items {
		if existing.target == target {
			existing.asked = now
			return existing, false
		}
	}
	q.seq++
	it := &item{id: q.seq, target: target, created: now, render: render, done: make(chan struct{}), outcome: Pending, asked: now}
	q.items = append(q.items, it)
	return it, true
}

func (q *Queue) remove(it *item) {
	if i := slices.Index(q.items, it); i >= 0 {
		q.items = slices.Delete(q.items, i, i+1)
	}
}

// Pending lists what waits for the human, oldest first.
func (q *Queue) Pending() []Summary {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.prune()
	var out []Summary
	for _, it := range q.items {
		if it.outcome == Pending {
			out = append(out, Summary{ID: it.id, Target: it.target, Created: it.created})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func (q *Queue) find(id int) (*item, error) {
	q.prune()
	for _, it := range q.items {
		if it.id == id && it.outcome == Pending {
			return it, nil
		}
	}
	return nil, fmt.Errorf("nothing waits for review as %d; what no read asks for any more is dropped", id)
}

// Show renders the item for the human with the words to hide as they are.
func (q *Queue) Show(id int) (Rendered, error) {
	q.mu.Lock()
	it, err := q.find(id)
	q.mu.Unlock()
	if err != nil {
		return Rendered{}, err
	}
	hidden, err := q.Hidden()
	if err != nil {
		return Rendered{}, err
	}
	return it.render(hidden)
}

// Decide approves the item or withholds it. An approved answer is rendered
// now, with the words to hide as the human last saw them, and that is what
// the VM receives, with what the human answered to its Ask.
func (q *Queue) Decide(id int, approve bool, answer string) error {
	q.mu.Lock()
	it, err := q.find(id)
	q.mu.Unlock()
	if err != nil {
		return err
	}
	var final Rendered
	if approve {
		hidden, err := q.Hidden()
		if err != nil {
			return err
		}
		if final, err = it.render(hidden); err != nil {
			return err
		}
		final.Answer = answer
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if it.outcome != Pending {
		return fmt.Errorf("%d was decided already", id)
	}
	it.final = final
	it.outcome = Withheld
	if approve {
		it.outcome = Approved
	}
	close(it.done)
	return nil
}
