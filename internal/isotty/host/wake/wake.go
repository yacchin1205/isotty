// Package wake keeps, on the host, the times an agent in the VM asked to be
// woken at, so that `isotty schedule run` can start the VM and resume the
// agent's conversation when the time comes, even after the VM powered
// itself off in between.
package wake

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// Request is one wake: the conversation to resume and what to tell it.
// A recurring one has Cron, and At is its next time.
type Request struct {
	ID      string    `json:"id"`
	Agent   string    `json:"agent"`
	Session string    `json:"session"`
	At      time.Time `json:"at"`
	Cron    string    `json:"cron,omitempty"`
	Prompt  string    `json:"prompt"`
	// FailingSince is when the tries that could not deliver the wake
	// began; a delivered one, or a recurring one moved on to its next
	// time, has none.
	FailingSince time.Time `json:"failing_since,omitzero"`
	// GivenUp is a one-time wake tried for MaxFailing: it is kept, not
	// delivered, so the human sees it and can try it again.
	GivenUp bool `json:"given_up,omitempty"`
	// Last is what became of the last try.
	Last *Result `json:"last,omitempty"`
}

// Result is what became of a try to deliver a wake.
type Result struct {
	At     time.Time `json:"at"`
	Text   string    `json:"text"`
	Failed bool      `json:"failed,omitempty"`
}

// MaxPrompt bounds a wake's prompt, which goes to the VM in one command.
const MaxPrompt = 8 << 10

// MaxFailing is how long a one-time wake that cannot be delivered is tried.
// What fails may wait for the human, a login that expired say, and a wake
// that never can be delivered must not start the VM for ever; it is then
// given up, and kept so.
const MaxFailing = 3 * time.Hour

// storeMu keeps the reads and writes of the wakes of this process in turn:
// the gateway adds a wake while a delivery moves another on.
var storeMu sync.Mutex

func (r Request) validate() error {
	if r.Agent != "claude" && r.Agent != "codex" {
		return fmt.Errorf("agent %q cannot be woken; claude and codex can", r.Agent)
	}
	if r.Session == "" || r.Prompt == "" || r.At.IsZero() {
		return errors.New("a wake needs a session, a time and a prompt")
	}
	if len(r.Prompt) > MaxPrompt {
		return fmt.Errorf("a wake's prompt is at most %d bytes", MaxPrompt)
	}
	if r.Cron != "" {
		if _, err := ParseCron(r.Cron); err != nil {
			return err
		}
	}
	return nil
}

// Path is where the project's wakes are kept, never synced: the VM asks
// the host through the gateway, and only the host acts on them.
func Path(homeDir, projectHash string) string {
	return filepath.Join(homeDir, "projects", projectHash+".wakes.json")
}

func Load(homeDir, projectHash string) ([]Request, error) {
	data, err := os.ReadFile(Path(homeDir, projectHash))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var requests []Request
	if err := json.Unmarshal(data, &requests); err != nil {
		return nil, fmt.Errorf("parse %s: %w", Path(homeDir, projectHash), err)
	}
	return requests, nil
}

func save(homeDir, projectHash string, requests []Request) error {
	sort.Slice(requests, func(i, j int) bool { return requests[i].At.Before(requests[j].At) })
	data, err := json.MarshalIndent(requests, "", "  ")
	if err != nil {
		return err
	}
	path := Path(homeDir, projectHash)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	next := path + ".next"
	if err := os.WriteFile(next, data, 0o600); err != nil {
		return err
	}
	return os.Rename(next, path)
}

// Add keeps a new wake and returns it with its id.
func Add(homeDir, projectHash string, request Request) (Request, error) {
	if err := request.validate(); err != nil {
		return Request{}, err
	}
	id := make([]byte, 6)
	if _, err := rand.Read(id); err != nil {
		return Request{}, err
	}
	request.ID = hex.EncodeToString(id)
	storeMu.Lock()
	defer storeMu.Unlock()
	requests, err := Load(homeDir, projectHash)
	if err != nil {
		return Request{}, err
	}
	return request, save(homeDir, projectHash, append(requests, request))
}

// update changes the stored copy of one wake, or removes it when change
// says so.
func update(homeDir, projectHash, id string, change func(*Request) (keep bool)) error {
	storeMu.Lock()
	defer storeMu.Unlock()
	requests, err := Load(homeDir, projectHash)
	if err != nil {
		return err
	}
	kept := requests[:0]
	for _, r := range requests {
		if r.ID == id && !change(&r) {
			continue
		}
		kept = append(kept, r)
	}
	return save(homeDir, projectHash, kept)
}

// Done is what follows a wake's time: a recurring one moves to its next
// time after now, which drops the times it missed; a one-time one is
// Due is the first wake whose time came and that is not given up.
func Due(requests []Request, now time.Time) (Request, bool) {
	for _, r := range requests {
		if !r.GivenUp && !r.At.After(now) {
			return r, true
		}
	}
	return Request{}, false
}

// Done records a delivered wake: a one-time one is forgotten, a recurring
// one moved to its next time.
func Done(homeDir, projectHash string, request Request, now time.Time, result string) error {
	if request.Cron == "" {
		_, _, err := Remove(homeDir, projectHash, request.ID)
		return err
	}
	cron, err := ParseCron(request.Cron)
	if err != nil {
		return err
	}
	return update(homeDir, projectHash, request.ID, func(r *Request) bool {
		r.At = cron.Next(now)
		r.FailingSince = time.Time{}
		r.Last = &Result{At: now, Text: result}
		return true
	})
}

// Postpone moves a wake to at, as when its conversation still had work.
func Postpone(homeDir, projectHash, id string, now, at time.Time, result string) error {
	return update(homeDir, projectHash, id, func(r *Request) bool {
		r.At = at
		r.Last = &Result{At: now, Text: result}
		return true
	})
}

// Outcome is what became of a wake that could not be delivered.
type Outcome int

const (
	// Retried: it is tried again.
	Retried Outcome = iota
	// Abandoned: a one-time wake tried for MaxFailing is given up.
	Abandoned
	// Skipped: a recurring wake whose next time came first moved on to it.
	Skipped
)

// Failed records a wake that could not be delivered at now, and moves it
// to be tried again after retry. A one-time one is tried for MaxFailing
// from its first failure; a recurring one until its next time, which it
// then waits for, so a failure the human mends in time does not cost that
// time.
func Failed(homeDir, projectHash string, request Request, now time.Time, retry time.Duration, why string) (Outcome, error) {
	var next time.Time
	if request.Cron != "" {
		cron, err := ParseCron(request.Cron)
		if err != nil {
			return Retried, err
		}
		next = cron.Next(now)
	}
	outcome := Retried
	err := update(homeDir, projectHash, request.ID, func(r *Request) bool {
		r.Last = &Result{At: now, Text: why, Failed: true}
		if r.FailingSince.IsZero() {
			r.FailingSince = now
		}
		r.At = now.Add(retry)
		switch {
		case r.Cron != "" && !r.At.Before(next):
			r.At, r.FailingSince, outcome = next, time.Time{}, Skipped
		case r.Cron == "" && r.At.Sub(r.FailingSince) > MaxFailing:
			r.GivenUp, outcome = true, Abandoned
		}
		return true
	})
	return outcome, err
}

// Rerun makes every wake of the project whose last try failed due now,
// given up or not, and tells how many.
func Rerun(homeDir, projectHash string, now time.Time) (int, error) {
	storeMu.Lock()
	defer storeMu.Unlock()
	requests, err := Load(homeDir, projectHash)
	if err != nil {
		return 0, err
	}
	n := 0
	for i := range requests {
		if r := &requests[i]; r.Last != nil && r.Last.Failed {
			r.At, r.GivenUp, r.FailingSince = now, false, time.Time{}
			n++
		}
	}
	if n == 0 {
		return 0, nil
	}
	return n, save(homeDir, projectHash, requests)
}

// Remove forgets a wake, and returns it.
func Remove(homeDir, projectHash, id string) (Request, bool, error) {
	var removed Request
	found := false
	err := update(homeDir, projectHash, id, func(r *Request) bool {
		removed, found = *r, true
		return false
	})
	return removed, found, err
}

// Forget removes every wake of the project, as `down` does: the
// conversations they would resume went with the VM.
func Forget(homeDir, projectHash string) error {
	storeMu.Lock()
	defer storeMu.Unlock()
	if err := os.Remove(Path(homeDir, projectHash)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
