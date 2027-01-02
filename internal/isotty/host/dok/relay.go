package dok

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yazawa/isotty/internal/isotty/host/gateway"
)

// inputURLTime is how long the URL of a task's input is good for. The task
// fetches it as it starts, which is after its wait for a GPU, so the time
// is long; the input itself goes when the task is deleted or its parent
// stops.
const inputURLTime = 24 * time.Hour

// fetchInput is what a task runs before its command: it brings the input
// into a directory of its own, with whichever of the three the image has,
// and the command starts there. Not in the image's working directory:
// that is the root in many an image, where a directory of the input named
// as one of the system's would be unpacked over it.
const fetchInput = `set -e
if [ -n "${ISOTTY_INPUT_URL:-}" ]; then
  mkdir /isotty-input
  cd /isotty-input
  if command -v curl >/dev/null; then curl -fsSL "$ISOTTY_INPUT_URL" -o .isotty-input.tgz
  elif command -v wget >/dev/null; then wget -q -O .isotty-input.tgz "$ISOTTY_INPUT_URL"
  elif command -v python3 >/dev/null; then python3 -c 'import os, urllib.request; urllib.request.urlretrieve(os.environ["ISOTTY_INPUT_URL"], ".isotty-input.tgz")'
  else echo "isotty: the image has none of curl, wget and python3 to fetch the input with" >&2; exit 127
  fi
  tar xzf .isotty-input.tgz
  rm .isotty-input.tgz
fi
exec "$@"`

// Store is what the relay needs of the bucket; Storage provides it, tests
// fake it.
type Store interface {
	Put(key string, data []byte) error
	Delete(key string) error
	GetURL(key string, expires time.Duration) string
}

// Event describes what the relay did with a task for the VM, or the
// request it refused, so the caller can record it in the VM audit log.
type Event struct {
	Operation string
	Name      string
	Task      string
	Shape     string
	Result    string
}

// View is a task as the VM is told of it.
type View struct {
	Name             string `json:"name"`
	Task             string `json:"task"`
	Status           string `json:"status"`
	Plan             string `json:"plan"`
	Image            string `json:"image"`
	ExitCode         *int   `json:"exit_code"`
	ExecutionSeconds *int   `json:"execution_seconds"`
	Artifact         bool   `json:"artifact"`
	ErrorMessage     string `json:"error_message"`
	CreatedAt        string `json:"created_at"`
}

// Relay runs and ends tasks of one parent within the agreement. The tasks
// of a parent are the ones that carry its tag: DOK keeps them, and the
// relay touches no other.
type Relay struct {
	cfg    Tasks
	api    API
	store  Store
	parent string
	tag    string
	// taken tells of a child VM of that name, with which a task shares
	// its names; nil for a project without child VMs.
	taken func(name string) (bool, error)
	// mu keeps the count the agreement bounds, and the names, from being
	// checked by two runs at once.
	mu sync.Mutex
	// settle is how long a cancelled task is waited for, and how often it
	// is looked at. Tests shorten them.
	settle, poll time.Duration
}

// NewRelay makes the relay of the parent VM named parent, of the project
// with that hash.
func NewRelay(cfg Tasks, api API, store Store, parent, projectHash string, taken func(name string) (bool, error)) *Relay {
	return &Relay{cfg: cfg, api: api, store: store, parent: parent, tag: "isotty-" + projectHash, taken: taken, settle: time.Minute, poll: 2 * time.Second}
}

const nameTag = "isotty-name-"

func nameOf(task Task) string {
	for _, tag := range task.Tags {
		if name, ok := strings.CutPrefix(tag, nameTag); ok {
			return name
		}
	}
	return ""
}

// ChildOf tells the VM a task was made for and the name the agent gave
// it there; ok is false for a task that is not a VM's child.
func ChildOf(task Task) (parent, name string, ok bool) {
	name = nameOf(task)
	parent, ok = strings.CutSuffix(task.Name, "-"+name)
	return parent, name, ok && name != ""
}

func (r *Relay) inputKey(name string) string {
	return "isotty/" + r.parent + "/" + name + ".tgz"
}

func view(task Task) View {
	v := View{Name: nameOf(task), Task: task.ID, Status: task.Status, Artifact: task.Artifact != nil, ErrorMessage: task.ErrorMessage, CreatedAt: task.CreatedAt}
	if len(task.Containers) == 1 {
		c := task.Containers[0]
		v.Plan, v.Image, v.ExitCode, v.ExecutionSeconds = c.Plan, c.Image, c.ExitCode, c.ExecutionSeconds
	}
	return v
}

// RefusedError reports a request outside the agreement; no credential is
// used for it.
type RefusedError struct{ err error }

func (e *RefusedError) Error() string { return e.err.Error() }

var errNoTask = errors.New("no such DOK task")

// Names are the names of the parent's tasks, for the child VMs, which
// share their names with them.
func (r *Relay) Names() ([]string, error) {
	tasks, err := r.tagged(r.tag)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(tasks))
	for _, task := range tasks {
		names = append(names, nameOf(task))
	}
	return names, nil
}

func (r *Relay) find(name string) (Task, error) {
	// What is no name is the name of no task, and is not made a tag or
	// the key of an object with.
	if !namePattern.MatchString(name) {
		return Task{}, fmt.Errorf("%q: %w", name, errNoTask)
	}
	tasks, err := r.tagged(r.tag, nameTag+name)
	if err != nil {
		return Task{}, err
	}
	if len(tasks) == 0 {
		return Task{}, fmt.Errorf("%s: %w", name, errNoTask)
	}
	return tasks[0], nil
}

// tagged are the tasks that carry every one of the tags. DOK is asked for
// them, and what it answers is held against the tags here: the tags are
// all that tells this parent's tasks from another project's and from the
// human's own, and how DOK reads more than one tag in a request is not
// what that rests on.
func (r *Relay) tagged(tags ...string) ([]Task, error) {
	tasks, err := r.api.List(tags...)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(tasks, func(task Task) bool {
		return slices.ContainsFunc(tags, func(tag string) bool { return !slices.Contains(task.Tags, tag) })
	}), nil
}

// run checks the agreement, puts the input where the task will fetch it,
// and creates the task.
func (r *Relay) run(req Request) (View, Event, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if req.TimeLimit == 0 {
		req.TimeLimit = int(r.cfg.TimeLimit().Seconds())
	}
	event := Event{Operation: "run", Name: req.Name, Shape: fmt.Sprintf("%s %s %ds", req.Plan, req.Image, req.TimeLimit)}
	refuse := func(err error) (View, Event, error) {
		event.Result = "refused"
		return View{}, event, &RefusedError{err}
	}
	fail := func(err error) (View, Event, error) {
		event.Result = err.Error()
		return View{}, event, err
	}
	tasks, err := r.tagged(r.tag)
	if err != nil {
		return fail(err)
	}
	live := 0
	for _, task := range tasks {
		if nameOf(task) == req.Name {
			return refuse(fmt.Errorf("a DOK task named %s exists already (%s); `isotty-child delete %s` removes it", req.Name, task.Status, req.Name))
		}
		if task.Live() {
			live++
		}
	}
	if r.taken != nil {
		taken, err := r.taken(req.Name)
		if err != nil {
			return fail(err)
		}
		if taken {
			return refuse(fmt.Errorf("a child VM named %s exists already", req.Name))
		}
	}
	if err := r.cfg.Allows(req, live); err != nil {
		return refuse(err)
	}
	spec := TaskSpec{
		Name: r.parent + "-" + req.Name, Tags: []string{r.tag, nameTag + req.Name},
		Image: req.Image, Plan: req.Plan, TimeLimit: time.Duration(req.TimeLimit) * time.Second,
		// sh -c <script> <name of the script> <the command…>
		Entrypoint: []string{"sh", "-c", fetchInput, "isotty"}, Command: req.Command,
	}
	if req.Input != nil {
		key := r.inputKey(req.Name)
		if err := r.store.Put(key, req.Input); err != nil {
			return fail(err)
		}
		spec.Environment = map[string]string{"ISOTTY_INPUT_URL": r.store.GetURL(key, inputURLTime)}
	}
	task, err := r.api.Create(spec)
	if err != nil {
		if req.Input != nil {
			err = errors.Join(err, r.store.Delete(r.inputKey(req.Name)))
		}
		return fail(err)
	}
	event.Task, event.Result = task.ID, task.Status
	return view(task), event, nil
}

// delete cancels the task when it waits or runs, and removes its record
// and its input: the name is free again.
func (r *Relay) delete(name string) (Event, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	event := Event{Operation: "delete", Name: name}
	fail := func(err error) (Event, error) {
		event.Result = err.Error()
		return event, err
	}
	task, err := r.find(name)
	if err != nil {
		return fail(err)
	}
	event.Task = task.ID
	if task.Live() {
		if err := r.api.Cancel(task.ID); err != nil {
			return fail(err)
		}
		// DOK takes a few seconds to stop a task it cancelled.
		deadline := time.Now().Add(r.settle)
		for task.Live() {
			if time.Now().After(deadline) {
				return fail(fmt.Errorf("DOK task %s was cancelled and is still %s after %s; look at it in DOK's control panel before taking it for stopped", task.ID, task.Status, r.settle))
			}
			time.Sleep(r.poll)
			if task, err = r.find(name); err != nil {
				return fail(err)
			}
		}
	}
	// The input first: once the record is gone, nothing leads to it.
	if err := r.store.Delete(r.inputKey(name)); err != nil {
		return fail(err)
	}
	if err := r.api.Delete(task.ID); err != nil {
		return fail(err)
	}
	// DOK's record of the task is gone now: how it ended is kept here.
	event.Result = "deleted, having " + ended(task)
	return event, nil
}

// ended tells how a task stands in the words of a record: its state, and
// for one that ran its exit code and the seconds it ran.
func ended(task Task) string {
	v := view(task)
	text := "been " + v.Status
	if v.ExitCode != nil {
		text += fmt.Sprintf(" with exit code %d", *v.ExitCode)
	}
	if v.ExecutionSeconds != nil {
		text += fmt.Sprintf(" after %d seconds", *v.ExecutionSeconds)
	}
	return text
}

// CancelAll cancels every task of the parent that waits or runs, and
// removes the inputs of all: the parent stops, and no GPU is to go on for
// it. The records stay, with what the tasks left.
func (r *Relay) CancelAll() ([]Event, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	tasks, err := r.tagged(r.tag)
	if err != nil {
		return nil, err
	}
	var events []Event
	var failed []error
	for _, task := range tasks {
		name := nameOf(task)
		if task.Live() {
			event := Event{Operation: "cancel", Name: name, Task: task.ID, Result: "cancelled"}
			if err := r.api.Cancel(task.ID); err != nil {
				event.Result = err.Error()
				failed = append(failed, err)
			}
			events = append(events, event)
		}
		if err := r.store.Delete(r.inputKey(name)); err != nil {
			failed = append(failed, err)
		}
	}
	return events, errors.Join(failed...)
}

// Handler serves the VM; the host gateway mounts it under /dok.
func Handler(relay *Relay, onEvent func(Event) error) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /status", func(w http.ResponseWriter, _ *http.Request) {
		gateway.WriteJSON(w, http.StatusOK, map[string]any{"agreement": relay.cfg, "parent": relay.parent, "max_input": MaxInput})
	})
	mux.HandleFunc("GET /list", func(w http.ResponseWriter, _ *http.Request) {
		tasks, err := relay.tagged(relay.tag)
		if err != nil {
			writeError(w, err)
			return
		}
		views := make([]View, 0, len(tasks))
		for _, task := range tasks {
			views = append(views, view(task))
		}
		gateway.WriteJSON(w, http.StatusOK, map[string]any{"tasks": views})
	})
	mux.HandleFunc("POST /run", func(w http.ResponseWriter, r *http.Request) {
		var req Request
		// The input is base64 in the JSON body: a third larger.
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, MaxInput/3*4+1<<20))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&req); err != nil {
			gateway.WriteError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
			return
		}
		task, event, err := relay.run(req)
		if recordErr := onEvent(event); recordErr != nil {
			err = errors.Join(err, fmt.Errorf("recording the audit event failed: %w", recordErr))
		}
		if err != nil {
			writeError(w, err)
			return
		}
		gateway.WriteJSON(w, http.StatusOK, map[string]any{"task": task})
	})
	mux.HandleFunc("POST /delete", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Name string `json:"name"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&req); err != nil {
			gateway.WriteError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
			return
		}
		event, err := relay.delete(req.Name)
		if recordErr := onEvent(event); recordErr != nil {
			err = errors.Join(err, fmt.Errorf("recording the audit event failed: %w", recordErr))
		}
		if err != nil {
			writeError(w, err)
			return
		}
		gateway.WriteJSON(w, http.StatusOK, map[string]string{"task": event.Task})
	})
	mux.HandleFunc("GET /logs", func(w http.ResponseWriter, r *http.Request) {
		task, err := relay.find(r.URL.Query().Get("name"))
		if err != nil {
			writeError(w, err)
			return
		}
		body, found, err := relay.api.Output(task.ID)
		if err != nil {
			writeError(w, err)
			return
		}
		if !found {
			gateway.WriteError(w, http.StatusNotFound, fmt.Sprintf("%s has no output: it is %s, and DOK keeps the output of a task from when it has run", nameOf(task), task.Status))
			return
		}
		defer body.Close()
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		io.Copy(w, body)
	})
	mux.HandleFunc("GET /fetch", func(w http.ResponseWriter, r *http.Request) {
		task, err := relay.find(r.URL.Query().Get("name"))
		if err != nil {
			writeError(w, err)
			return
		}
		if task.Artifact == nil {
			gateway.WriteError(w, http.StatusNotFound, fmt.Sprintf("%s has no artifact: it is %s, and DOK makes the artifact of a task once it has ended, from what is in $SAKURA_ARTIFACT_DIR", nameOf(task), task.Status))
			return
		}
		body, err := relay.api.Artifact(task.Artifact.ID)
		if err != nil {
			writeError(w, err)
			return
		}
		defer body.Close()
		w.Header().Set("Content-Type", "application/gzip")
		io.Copy(w, body)
	})
	return mux
}

func writeError(w http.ResponseWriter, err error) {
	var refused *RefusedError
	switch {
	case errors.As(err, &refused):
		gateway.WriteError(w, http.StatusForbidden, err.Error())
	case errors.Is(err, errNoTask):
		gateway.WriteError(w, http.StatusNotFound, err.Error())
	default:
		gateway.WriteError(w, http.StatusBadGateway, err.Error())
	}
}
