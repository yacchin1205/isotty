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
)

// Rendered is an answer as the VM would receive it, and as the human reads
// it.
type Rendered struct {
	ContentType string        `json:"content_type"`
	Content     string        `json:"content"`
	Marks       []redact.Mark `json:"marks,omitempty"`
	// Display is the answer laid out for the human to read.
	Display string `json:"display"`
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
	hiddenPath string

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
		q = &Queue{hiddenPath: path}
		registry[path] = q
	}
	return q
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

// Wait puts the answer to the read at target before the human, or joins
// the item already there for the same read, and waits up to timeout for
// the decision. An approved answer is rendered once more as it is
// delivered. A decision reaches one read; the next read of the same
// target waits for the human again.
func (q *Queue) Wait(ctx context.Context, target string, render Render, timeout time.Duration) (Rendered, Outcome, int, error) {
	q.mu.Lock()
	var it *item
	for _, existing := range q.items {
		if existing.target == target {
			it = existing
		}
	}
	if it == nil {
		q.seq++
		it = &item{id: q.seq, target: target, created: time.Now(), render: render, done: make(chan struct{}), outcome: Pending}
		q.items = append(q.items, it)
	}
	q.mu.Unlock()

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-it.done:
	case <-timer.C:
		return Rendered{}, Pending, it.id, nil
	case <-ctx.Done():
		return Rendered{}, Pending, it.id, nil
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	q.remove(it)
	return it.final, it.outcome, it.id, nil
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
	for _, it := range q.items {
		if it.id == id && it.outcome == Pending {
			return it, nil
		}
	}
	return nil, fmt.Errorf("nothing waits for review as %d", id)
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
