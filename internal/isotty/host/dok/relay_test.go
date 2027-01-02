package dok

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yazawa/isotty/internal/isotty/host/gateway"
)

// fakeDOK keeps tasks as DOK does: by id, with their tags. A cancelled
// task stays as it was for one look more, as DOK takes a moment to stop
// one.
type fakeDOK struct {
	tasks     []*Task
	output    map[string]string
	artifacts map[string]string
	calls     []string
	stopping  map[string]bool
	// anyTag makes List answer with the tasks that carry one of the tags
	// asked for, where DOK was seen to answer with those that carry all.
	anyTag bool
}

func newFakeDOK() *fakeDOK {
	return &fakeDOK{output: map[string]string{}, artifacts: map[string]string{}, stopping: map[string]bool{}}
}

func (f *fakeDOK) Create(spec TaskSpec) (Task, error) {
	f.calls = append(f.calls, "create "+spec.Name)
	task := &Task{ID: fmt.Sprintf("t%d", len(f.tasks)+1), Name: spec.Name, Status: StatusWaiting, Tags: spec.Tags,
		Containers: []Container{{Image: spec.Image, Plan: spec.Plan}}}
	f.tasks = append(f.tasks, task)
	return *task, nil
}

func (f *fakeDOK) List(tags ...string) ([]Task, error) {
	var found []Task
	for _, task := range f.tasks {
		if f.stopping[task.ID] {
			delete(f.stopping, task.ID)
		} else if task.Status == "stopping" {
			task.Status = "canceled"
		}
		lacks := func(tag string) bool { return !slices.Contains(task.Tags, tag) }
		if f.anyTag && !slices.ContainsFunc(tags, func(tag string) bool { return !lacks(tag) }) {
			continue
		}
		if f.anyTag || !slices.ContainsFunc(tags, lacks) {
			shown := *task
			if shown.Status == "stopping" {
				shown.Status = StatusRunning
			}
			found = append(found, shown)
		}
	}
	return found, nil
}

func (f *fakeDOK) task(id string) *Task {
	for _, task := range f.tasks {
		if task.ID == id {
			return task
		}
	}
	panic("no task " + id)
}

func (f *fakeDOK) Cancel(id string) error {
	f.calls = append(f.calls, "cancel "+id)
	f.task(id).Status = "stopping"
	f.stopping[id] = true
	return nil
}

func (f *fakeDOK) Delete(id string) error {
	f.calls = append(f.calls, "delete "+id)
	f.tasks = slices.DeleteFunc(f.tasks, func(task *Task) bool { return task.ID == id })
	return nil
}

func (f *fakeDOK) Output(id string) (io.ReadCloser, bool, error) {
	output, found := f.output[id]
	return io.NopCloser(strings.NewReader(output)), found, nil
}

func (f *fakeDOK) Artifact(id string) (io.ReadCloser, error) {
	return io.NopCloser(strings.NewReader(f.artifacts[id])), nil
}

// ends has the task end as DOK tells of one that ran.
func (f *fakeDOK) ends(id, status string, exit int, output string) {
	task := f.task(id)
	seconds := 12
	task.Status, task.Containers[0].ExitCode, task.Containers[0].ExecutionSeconds = status, &exit, &seconds
	task.Artifact = &Artifact{ID: "a-" + id}
	f.output[id], f.artifacts["a-"+id] = output, "the artifact of "+id
}

type fakeStore struct{ files map[string]string }

func (s *fakeStore) Put(key string, data []byte) error { s.files[key] = string(data); return nil }
func (s *fakeStore) Delete(key string) error           { delete(s.files, key); return nil }
func (s *fakeStore) GetURL(key string, expires time.Duration) string {
	return fmt.Sprintf("https://bucket/%s?for=%s", key, expires)
}

type dokGateway struct {
	t      *testing.T
	url    string
	dok    *fakeDOK
	store  *fakeStore
	events *[]Event
	vms    map[string]bool
}

// newDokGateway serves a parent that may have two tasks at once, on the
// plan h100-80gb, for half an hour at most.
func newDokGateway(t *testing.T, dok *fakeDOK, store *fakeStore, parent, hash string) *dokGateway {
	t.Helper()
	g := &dokGateway{t: t, dok: dok, store: store, events: &[]Event{}, vms: map[string]bool{}}
	relay := NewRelay(Tasks{Max: 2, Plans: []string{"h100-80gb"}, MaxTimeLimit: "30m"}, dok, store, parent, hash,
		func(name string) (bool, error) { return g.vms[name], nil })
	relay.settle, relay.poll = time.Second, time.Millisecond
	server := httptest.NewServer(Handler(relay, func(event Event) error {
		*g.events = append(*g.events, event)
		return nil
	}))
	t.Cleanup(server.Close)
	g.url = server.URL
	return g
}

// ask sends a request and returns the status and the body, decoded when
// it is JSON.
func (g *dokGateway) ask(method, path string, body any) (int, map[string]any, string) {
	g.t.Helper()
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			g.t.Fatal(err)
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequest(method, g.url+path, reader)
	if err != nil {
		g.t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		g.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		g.t.Fatal(err)
	}
	var payload map[string]any
	if resp.Header.Get("Content-Type") == "application/json" {
		if err := json.Unmarshal(raw, &payload); err != nil {
			g.t.Fatalf("%s %s: %v: %s", method, path, err, raw)
		}
	}
	return resp.StatusCode, payload, string(raw)
}

func run(name string) map[string]any {
	return map[string]any{"name": name, "plan": "h100-80gb", "image": "pytorch/pytorch:2.5", "command": []string{"python3", "eval.py"}, "time_limit": 1200}
}

// A task is run as the agent asked for it: under the parent's name and
// tag, with the time limit, and with the command after what fetches the
// input, which waits in the bucket behind a URL the task alone is given.
func TestATaskRunsWithItsInput(t *testing.T) {
	dok, store := newFakeDOK(), &fakeStore{files: map[string]string{}}
	var created TaskSpec
	recording := &recordingDOK{fakeDOK: dok, created: &created}
	g := &dokGateway{t: t, dok: dok, store: store, events: &[]Event{}, vms: map[string]bool{}}
	relay := NewRelay(Tasks{Max: 2, Plans: []string{"h100-80gb"}, MaxTimeLimit: "30m"}, recording, store, "isotty-abc", "abc", nil)
	server := httptest.NewServer(Handler(relay, func(event Event) error { *g.events = append(*g.events, event); return nil }))
	defer server.Close()
	g.url = server.URL

	body := run("eval")
	body["input"] = []byte("a gzipped tar")
	status, payload, raw := g.ask("POST", "/run", body)
	if status != http.StatusOK {
		t.Fatalf("run: %d %s", status, raw)
	}
	task := payload["task"].(map[string]any)
	if task["name"] != "eval" || task["status"] != "waiting" || task["plan"] != "h100-80gb" || task["task"] != "t1" {
		t.Fatalf("task = %v", task)
	}
	if created.Name != "isotty-abc-eval" || !slices.Equal(created.Tags, []string{"isotty-abc", "isotty-name-eval"}) || created.TimeLimit != 20*time.Minute ||
		created.Image != "pytorch/pytorch:2.5" || !slices.Equal(created.Command, []string{"python3", "eval.py"}) {
		t.Fatalf("created %+v", created)
	}
	if len(created.Entrypoint) != 4 || created.Entrypoint[0] != "sh" || !strings.HasSuffix(created.Entrypoint[2], `exec "$@"`) {
		t.Fatalf("entrypoint = %q", created.Entrypoint)
	}
	if store.files["isotty/isotty-abc/eval.tgz"] != "a gzipped tar" || created.Environment["ISOTTY_INPUT_URL"] != "https://bucket/isotty/isotty-abc/eval.tgz?for=24h0m0s" {
		t.Fatalf("input: files %v, environment %v", store.files, created.Environment)
	}
	if got := *g.events; len(got) != 1 || got[0] != (Event{Operation: "run", Name: "eval", Task: "t1", Shape: "h100-80gb pytorch/pytorch:2.5 1200s", Result: "waiting"}) {
		t.Fatalf("events = %+v", got)
	}

	// Without a time limit the task gets the longest the agreement allows,
	// and without input nothing is put in the bucket.
	body = run("plain")
	delete(body, "time_limit")
	if status, _, raw := g.ask("POST", "/run", body); status != http.StatusOK || created.TimeLimit != 30*time.Minute || created.Environment != nil || len(store.files) != 1 {
		t.Fatalf("run without input: %d %s, created %+v, files %v", status, raw, created, store.files)
	}
}

type recordingDOK struct {
	*fakeDOK
	created *TaskSpec
}

func (r *recordingDOK) Create(spec TaskSpec) (Task, error) {
	*r.created = spec
	return r.fakeDOK.Create(spec)
}

// What is outside the agreement is refused before DOK or the bucket is
// asked for anything: a plan not agreed to, a time limit over the
// agreement's or under DOK's least, a task more than may wait or run, a
// name a task or a child VM already has.
func TestATaskOutsideTheAgreementIsRefused(t *testing.T) {
	dok, store := newFakeDOK(), &fakeStore{files: map[string]string{}}
	g := newDokGateway(t, dok, store, "isotty-abc", "abc")
	g.vms["web"] = true
	with := func(name string, change func(map[string]any)) map[string]any {
		body := run(name)
		body["input"] = []byte("x")
		change(body)
		return body
	}
	for what, body := range map[string]map[string]any{
		"plan v100-32gb is not one this project may use: h100-80gb":       with("a", func(b map[string]any) { b["plan"] = "v100-32gb" }),
		"time limit of 1860 seconds is over the 30m this project may use": with("a", func(b map[string]any) { b["time_limit"] = 1860 }),
		// So many seconds that, as a duration, they would come out as ten minutes.
		"time limit of 18446744674 seconds is over the 30m this project may use": with("a", func(b map[string]any) { b["time_limit"] = 18446744674 }),
		"time limit 9m59s is under the 10m0s DOK takes at least":                 with("a", func(b map[string]any) { b["time_limit"] = 599 }),
		"a child VM named web exists already":                                    with("web", func(map[string]any) {}),
		"invalid name \"Eval\"":                                                  with("Eval", func(map[string]any) {}),
		"a task needs a command to run":                                          with("a", func(b map[string]any) { b["command"] = []string{} }),
		"invalid image \"py torch\"":                                             with("a", func(b map[string]any) { b["image"] = "py torch" }),
	} {
		status, payload, raw := g.ask("POST", "/run", body)
		if status != http.StatusForbidden || !strings.Contains(payload["error"].(string), what) {
			t.Errorf("%s: %d %s", what, status, raw)
		}
	}
	if len(dok.calls) != 0 || len(store.files) != 0 {
		t.Fatalf("DOK was asked %v and the bucket holds %v", dok.calls, store.files)
	}

	for _, name := range []string{"one", "two"} {
		if status, _, raw := g.ask("POST", "/run", run(name)); status != http.StatusOK {
			t.Fatalf("run %s: %d %s", name, status, raw)
		}
	}
	if status, payload, _ := g.ask("POST", "/run", run("three")); status != http.StatusForbidden || !strings.Contains(payload["error"].(string), "may have 2 DOK task(s) waiting or running and has 2") {
		t.Fatalf("a third task: %d %v", status, payload)
	}
	dok.ends("t1", "done", 0, "")
	if status, payload, _ := g.ask("POST", "/run", run("one")); status != http.StatusForbidden || !strings.Contains(payload["error"].(string), "a DOK task named one exists already (done)") {
		t.Fatalf("the name of a task that ended: %d %v", status, payload)
	}
	if status, _, raw := g.ask("POST", "/run", run("three")); status != http.StatusOK {
		t.Fatalf("a task after one ended: %d %s", status, raw)
	}
	refused := 0
	for _, event := range *g.events {
		if event.Result == "refused" {
			refused++
		}
	}
	if refused != 10 {
		t.Fatalf("%d refusals recorded: %+v", refused, *g.events)
	}
}

// What a task left is read once it has ended: its output, its exit code
// and its artifact. A task that has not run has neither output nor
// artifact, and says why.
func TestWhatATaskLeftIsRead(t *testing.T) {
	dok, store := newFakeDOK(), &fakeStore{files: map[string]string{}}
	g := newDokGateway(t, dok, store, "isotty-abc", "abc")
	g.ask("POST", "/run", run("eval"))
	if status, payload, _ := g.ask("GET", "/logs?name=eval", nil); status != http.StatusNotFound || !strings.Contains(payload["error"].(string), "eval has no output: it is waiting") {
		t.Fatalf("logs of a waiting task: %d %v", status, payload)
	}
	if status, payload, _ := g.ask("GET", "/fetch?name=eval", nil); status != http.StatusNotFound || !strings.Contains(payload["error"].(string), "eval has no artifact: it is waiting") {
		t.Fatalf("artifact of a waiting task: %d %v", status, payload)
	}
	dok.ends("t1", "error", 7, "out\nerr\n")
	_, payload, _ := g.ask("GET", "/list", nil)
	task := payload["tasks"].([]any)[0].(map[string]any)
	if task["name"] != "eval" || task["status"] != "error" || task["exit_code"] != float64(7) || task["execution_seconds"] != float64(12) || task["artifact"] != true {
		t.Fatalf("listed %v", task)
	}
	if status, _, raw := g.ask("GET", "/logs?name=eval", nil); status != http.StatusOK || raw != "out\nerr\n" {
		t.Fatalf("logs: %d %q", status, raw)
	}
	if status, _, raw := g.ask("GET", "/fetch?name=eval", nil); status != http.StatusOK || raw != "the artifact of t1" {
		t.Fatalf("artifact: %d %q", status, raw)
	}
	if status, _, _ := g.ask("GET", "/logs?name=other", nil); status != http.StatusNotFound {
		t.Fatalf("logs of no task: %d", status)
	}
}

// Deleting a task that runs cancels it, waits for DOK to have stopped it,
// and removes its record and its input; the name is free again.
func TestDeletingATaskCancelsIt(t *testing.T) {
	dok, store := newFakeDOK(), &fakeStore{files: map[string]string{}}
	g := newDokGateway(t, dok, store, "isotty-abc", "abc")
	body := run("eval")
	body["input"] = []byte("x")
	g.ask("POST", "/run", body)
	dok.task("t1").Status = StatusRunning
	if status, payload, raw := g.ask("POST", "/delete", map[string]string{"name": "eval"}); status != http.StatusOK || payload["task"] != "t1" {
		t.Fatalf("delete: %d %s", status, raw)
	}
	if !slices.Equal(dok.calls, []string{"create isotty-abc-eval", "cancel t1", "delete t1"}) || len(store.files) != 0 {
		t.Fatalf("DOK was asked %v, the bucket holds %v", dok.calls, store.files)
	}
	// The record says how the task ended, which DOK no longer tells.
	if last := (*g.events)[len(*g.events)-1]; last != (Event{Operation: "delete", Name: "eval", Task: "t1", Result: "deleted, having been canceled"}) {
		t.Fatalf("recorded %+v", last)
	}
	if status, _, raw := g.ask("POST", "/run", run("eval")); status != http.StatusOK {
		t.Fatalf("the name after the delete: %d %s", status, raw)
	}
	if status, _, _ := g.ask("POST", "/delete", map[string]string{"name": "gone"}); status != http.StatusNotFound {
		t.Fatalf("delete of no task: %d", status)
	}
}

// A parent sees and touches its own tasks only, whatever another parent's
// are named.
func TestAParentTouchesItsOwnTasksOnly(t *testing.T) {
	dok, store := newFakeDOK(), &fakeStore{files: map[string]string{}}
	ours, theirs := newDokGateway(t, dok, store, "isotty-abc", "abc"), newDokGateway(t, dok, store, "isotty-def", "def")
	theirs.ask("POST", "/run", run("eval"))
	dok.ends("t1", "done", 0, "theirs")
	if _, payload, _ := ours.ask("GET", "/list", nil); len(payload["tasks"].([]any)) != 0 {
		t.Fatalf("listed another parent's: %v", payload)
	}
	for _, path := range []string{"/logs?name=eval", "/fetch?name=eval"} {
		if status, _, raw := ours.ask("GET", path, nil); status != http.StatusNotFound {
			t.Fatalf("%s of another parent's task: %d %s", path, status, raw)
		}
	}
	if status, _, _ := ours.ask("POST", "/delete", map[string]string{"name": "eval"}); status != http.StatusNotFound || len(dok.tasks) != 1 {
		t.Fatalf("deleted another parent's task: %d, tasks %v", status, dok.tasks)
	}
	if status, _, raw := ours.ask("POST", "/run", run("eval")); status != http.StatusOK {
		t.Fatalf("the same name under another parent: %d %s", status, raw)
	}
}

// When the parent stops, its tasks that wait or run are cancelled and the
// inputs go; what ended stays to be read, and another parent's tasks are
// left alone.
func TestAStoppingParentCancelsItsTasks(t *testing.T) {
	dok, store := newFakeDOK(), &fakeStore{files: map[string]string{}}
	relay := NewRelay(Tasks{Max: 3, Plans: []string{"h100-80gb"}, MaxTimeLimit: "30m"}, dok, store, "isotty-abc", "abc", nil)
	other := NewRelay(Tasks{Max: 3, Plans: []string{"h100-80gb"}, MaxTimeLimit: "30m"}, dok, store, "isotty-def", "def", nil)
	for _, name := range []string{"waits", "runs", "ended"} {
		if _, _, err := relay.run(Request{Name: name, Plan: "h100-80gb", Image: "i", Command: []string{"c"}, Input: []byte("x")}); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := other.run(Request{Name: "theirs", Plan: "h100-80gb", Image: "i", Command: []string{"c"}, Input: []byte("x")}); err != nil {
		t.Fatal(err)
	}
	dok.task("t2").Status = StatusRunning
	dok.ends("t3", "done", 0, "")
	dok.calls = nil
	events, err := relay.CancelAll()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(dok.calls, []string{"cancel t1", "cancel t2"}) {
		t.Fatalf("DOK was asked %v", dok.calls)
	}
	if len(events) != 2 || events[0] != (Event{Operation: "cancel", Name: "waits", Task: "t1", Result: "cancelled"}) {
		t.Fatalf("events = %+v", events)
	}
	if len(store.files) != 1 || store.files["isotty/isotty-def/theirs.tgz"] != "x" {
		t.Fatalf("the bucket holds %v", store.files)
	}
	if len(dok.tasks) != 4 {
		t.Fatalf("records were removed: %v", dok.tasks)
	}
}

// The agent's way through a task with the client in its VM: it runs a
// command with a directory of input, sees the task wait and end, reads its
// output, brings what it left into a directory, and deletes it. This
// project has no child VMs.
func TestTheClientRunsATaskAndBringsBackWhatItLeft(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not installed")
	}
	fake, store := newFakeDOK(), &fakeStore{files: map[string]string{}}
	relay := NewRelay(Tasks{Max: 1, Plans: []string{"h100-80gb"}, MaxTimeLimit: "30m"}, fake, store, "isotty-abc", "abc", nil)
	relay.settle, relay.poll = time.Second, time.Millisecond
	mux := http.NewServeMux()
	mux.Handle("/dok/", http.StripPrefix("/dok", Handler(relay, func(Event) error { return nil })))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		gateway.WriteError(w, http.StatusNotFound, "the host serves nothing at "+r.URL.Path+" for this project now")
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	home := t.TempDir()
	script := filepath.Join(home, "isotty-child")
	// The client is the child VMs' too, and is kept with them.
	source, err := os.ReadFile("../child/assets/isotty-child.py")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(script, []byte(strings.ReplaceAll(gateway.Client(string(source)), "http://127.0.0.1:__ISOTTY_GATEWAY_PORT__", server.URL)), 0o755); err != nil {
		t.Fatal(err)
	}
	client := func(args ...string) (string, int) {
		cmd := exec.Command("python3", append([]string{script}, args...)...)
		cmd.Env = append(os.Environ(), "HOME="+home)
		out, err := cmd.CombinedOutput()
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return string(out), exit.ExitCode()
		} else if err != nil {
			t.Fatal(err)
		}
		return string(out), 0
	}

	if out, code := client("status"); code != 0 || !strings.Contains(out, "up to 1 task(s) waiting or running, on the plan(s) h100-80gb") || strings.Contains(out, "child VM") {
		t.Fatalf("status = %q, %d", out, code)
	}
	input := filepath.Join(home, "input")
	if err := os.MkdirAll(filepath.Join(input, "data"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{"eval.py": "print('hi')\n", "data/prompts.txt": "one\ntwo\n"} {
		if err := os.WriteFile(filepath.Join(input, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	out, code := client("run", "eval", "--plan", "h100-80gb", "--image", "pytorch/pytorch:2.5", "--time-limit", "20m", "--input", input, "--", "python3", "eval.py", "--out", "/opt/artifact")
	if code != 0 || !strings.Contains(out, "eval\twaiting\th100-80gb\tpytorch/pytorch:2.5\texit -\t-\t-") {
		t.Fatalf("run = %q, %d", out, code)
	}
	// What was put in the bucket is the directory's contents, packed.
	packed, err := gzip.NewReader(strings.NewReader(store.files["isotty/isotty-abc/eval.tgz"]))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for reader := tar.NewReader(packed); ; {
		header, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, header.Name)
	}
	if !slices.Equal(names, []string{"data/", "data/prompts.txt", "eval.py"}) {
		t.Fatalf("the input holds %v", names)
	}

	if out, code := client("run", "again", "--plan", "h100-80gb", "--image", "i", "--", "true"); code != 1 || !strings.Contains(out, "may have 1 DOK task(s) waiting or running and has 1") {
		t.Fatalf("a second task = %q, %d", out, code)
	}
	if out, code := client("logs", "eval"); code != 1 || !strings.Contains(out, "eval has no output: it is waiting") {
		t.Fatalf("logs of a waiting task = %q, %d", out, code)
	}

	// The task ends, having left two files in its artifact directory.
	var artifact bytes.Buffer
	zipped := gzip.NewWriter(&artifact)
	writer := tar.NewWriter(zipped)
	for name, content := range map[string]string{"answers.jsonl": "{}\n", "timing.txt": "95 s\n"} {
		if err := writer.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(content))}); err != nil {
			t.Fatal(err)
		}
		writer.Write([]byte(content))
	}
	writer.Close()
	zipped.Close()
	fake.ends("t1", "done", 0, "loaded the model\n95 s\n")
	fake.artifacts["a-t1"] = artifact.String()

	if out, code := client("list"); code != 0 || !strings.Contains(out, "eval\tdone\th100-80gb\tpytorch/pytorch:2.5\texit 0\t12s\tartifact") {
		t.Fatalf("list = %q, %d", out, code)
	}
	if out, code := client("logs", "eval"); code != 0 || out != "loaded the model\n95 s\n" {
		t.Fatalf("logs = %q, %d", out, code)
	}
	results := filepath.Join(home, "results")
	if out, code := client("fetch", "eval", results); code != 0 || !strings.Contains(out, "2 file(s) of eval in "+results) {
		t.Fatalf("fetch = %q, %d", out, code)
	}
	if got, err := os.ReadFile(filepath.Join(results, "timing.txt")); err != nil || string(got) != "95 s\n" {
		t.Fatalf("fetched %q %v", got, err)
	}
	if out, code := client("ssh", "eval"); code != 1 || !strings.Contains(out, "eval is a DOK task, which cannot be entered") {
		t.Fatalf("ssh = %q, %d", out, code)
	}
	if out, code := client("delete", "eval"); code != 0 || !strings.Contains(out, "deleted DOK task t1") || len(fake.tasks) != 0 || len(store.files) != 0 {
		t.Fatalf("delete = %q, %d; tasks %v, files %v", out, code, fake.tasks, store.files)
	}
	// What was fetched stays after the task is gone.
	if _, err := os.Stat(filepath.Join(results, "answers.jsonl")); err != nil {
		t.Fatal(err)
	}
}

// A parent reaches its own tasks only, whatever DOK answers to the tags
// it is asked with: here it answers with the tasks that carry one of
// them, another project's task of the same name among them. And what is
// no name finds no task.
func TestAParentReachesItsOwnTasksOnly(t *testing.T) {
	dok, store := newFakeDOK(), &fakeStore{files: map[string]string{}}
	theirs := newDokGateway(t, dok, store, "isotty-def", "def")
	body := run("eval")
	body["input"] = []byte("x")
	theirs.ask("POST", "/run", body)
	dok.ends("t1", "done", 0, "their output\n")
	dok.anyTag = true

	g := newDokGateway(t, dok, store, "isotty-abc", "abc")
	if _, payload, _ := g.ask("GET", "/list", nil); len(payload["tasks"].([]any)) != 0 {
		t.Fatalf("listed %v", payload)
	}
	for _, path := range []string{"/logs?name=eval", "/fetch?name=eval", "/logs?name=", "/logs?name=..%2F..%2Fx"} {
		if status, _, raw := g.ask("GET", path, nil); status != http.StatusNotFound {
			t.Fatalf("%s: %d %s", path, status, raw)
		}
	}
	for _, name := range []string{"eval", "", "../../x"} {
		if status, _, raw := g.ask("POST", "/delete", map[string]string{"name": name}); status != http.StatusNotFound {
			t.Fatalf("delete %q: %d %s", name, status, raw)
		}
	}
	if len(dok.tasks) != 1 || len(store.files) != 1 {
		t.Fatalf("their task and its input: %d task(s), bucket %v", len(dok.tasks), store.files)
	}
	// The name is theirs in their project, and free in this one.
	if status, _, raw := g.ask("POST", "/run", run("eval")); status != http.StatusOK {
		t.Fatalf("run: %d %s", status, raw)
	}
	if _, payload, _ := g.ask("GET", "/list", nil); len(payload["tasks"].([]any)) != 1 {
		t.Fatalf("listed %v", payload)
	}
}
