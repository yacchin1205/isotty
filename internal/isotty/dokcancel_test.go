package isotty

import (
	"bytes"
	"io"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yazawa/isotty/internal/isotty/host/dok"
	vmcfg "github.com/yazawa/isotty/internal/isotty/vm"
)

// stoppedParentDOK is DOK with the tasks of two parents, as a stopping
// parent finds it.
type stoppedParentDOK struct {
	tasks     []dok.Task
	cancelled []string
}

func (d *stoppedParentDOK) Create(dok.TaskSpec) (dok.Task, error) {
	panic("not asked of a stopping parent")
}
func (d *stoppedParentDOK) Delete(string) error { panic("not asked of a stopping parent") }
func (d *stoppedParentDOK) Output(string) (io.ReadCloser, bool, error) {
	panic("not asked of a stopping parent")
}
func (d *stoppedParentDOK) Artifact(string) (io.ReadCloser, error) {
	panic("not asked of a stopping parent")
}
func (d *stoppedParentDOK) Cancel(id string) error {
	d.cancelled = append(d.cancelled, id)
	return nil
}
func (d *stoppedParentDOK) List(tags ...string) ([]dok.Task, error) {
	var found []dok.Task
	for _, task := range d.tasks {
		if !slices.ContainsFunc(tags, func(tag string) bool { return !slices.Contains(task.Tags, tag) }) {
			found = append(found, task)
		}
	}
	return found, nil
}

type stoppedParentBucket struct{ deleted []string }

func (b *stoppedParentBucket) Put(string, []byte) error { panic("not asked of a stopping parent") }
func (b *stoppedParentBucket) GetURL(string, time.Duration) string {
	panic("not asked of a stopping parent")
}
func (b *stoppedParentBucket) Delete(key string) error {
	b.deleted = append(b.deleted, key)
	return nil
}

// A VM that stops has its tasks on DOK cancelled, those that wait and
// those that run, and their inputs removed, whether or not the project is
// still agreed to run tasks; another VM's tasks go on. A host without
// DOK's key asks DOK nothing.
func TestAStoppingVMCancelsItsDokTasks(t *testing.T) {
	home := t.TempDir()
	t.Setenv("ISOTTY_HOME", home)
	api := &stoppedParentDOK{tasks: []dok.Task{
		{ID: "t1", Status: dok.StatusWaiting, Tags: []string{"isotty-abc", "isotty-name-waits"}},
		{ID: "t2", Status: dok.StatusRunning, Tags: []string{"isotty-abc", "isotty-name-runs"}},
		{ID: "t3", Status: "done", Tags: []string{"isotty-abc", "isotty-name-ended"}},
		{ID: "t4", Status: dok.StatusRunning, Tags: []string{"isotty-def", "isotty-name-theirs"}},
	}}
	bucket := &stoppedParentBucket{}
	backends := dokBackends
	asked := false
	dokBackends = func(dok.HostConfig) (dok.API, dok.Store) {
		asked = true
		return api, bucket
	}
	t.Cleanup(func() { dokBackends = backends })
	var out bytes.Buffer
	app := &App{stdout: &out, stderr: &out}
	conn := vmcfg.GCPConnection{InstanceName: "isotty-abc"}

	if err := app.cancelDokTasks(conn, false); err != nil || asked {
		t.Fatalf("a host without DOK's key: %v, asked %v", err, asked)
	}

	hostFile := "zone: is1a\naccess_token: t\naccess_token_secret: s\nendpoint: e\nregion: r\nbucket: b\naccess_key_id: k\nsecret_access_key: ks\n"
	if err := os.WriteFile(dok.HostConfigPath(home), []byte(hostFile), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := app.cancelDokTasks(conn, false); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(api.cancelled, []string{"t1", "t2"}) {
		t.Fatalf("cancelled %v", api.cancelled)
	}
	if !slices.Equal(bucket.deleted, []string{"isotty/isotty-abc/waits.tgz", "isotty/isotty-abc/runs.tgz", "isotty/isotty-abc/ended.tgz"}) {
		t.Fatalf("inputs removed: %v", bucket.deleted)
	}
	if got := out.String(); strings.Count(got, "\n") != 2 || !strings.Contains(got, "==> Cancelling DOK task runs (t2): cancelled") {
		t.Fatalf("said %q", got)
	}

	// `isotty list` shows the tasks made for a VM as its children, whatever
	// state they are in, and no other task of the account.
	for i, name := range []string{"isotty-abc-waits", "isotty-abc-runs", "isotty-abc-ended", "isotty-def-theirs"} {
		api.tasks[i].Name = name
	}
	api.tasks = append(api.tasks, dok.Task{ID: "t5", Name: "a task of the human's own", Status: dok.StatusRunning, Tags: []string{"mine"}})
	rows, err := app.dokRows()
	want := []listRow{
		{ID: "dok:is1a:isotty-abc-waits", Status: "WAITING", Project: "child of isotty-abc"},
		{ID: "dok:is1a:isotty-abc-runs", Status: "RUNNING", Project: "child of isotty-abc"},
		{ID: "dok:is1a:isotty-abc-ended", Status: "DONE", Project: "child of isotty-abc"},
		{ID: "dok:is1a:isotty-def-theirs", Status: "RUNNING", Project: "child of isotty-def"},
	}
	if err != nil || !slices.Equal(rows, want) {
		t.Fatalf("rows %+v, %v", rows, err)
	}
}
