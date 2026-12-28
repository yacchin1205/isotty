package dir

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yazawa/isotty/internal/isotty/host/review"
)

type testRelay struct {
	root    string
	server  *httptest.Server
	reviews *review.Queue
	mu      sync.Mutex
	records []Delivery
}

// newTestRelay serves a directory named notes with files of the kinds the
// tests read, and a link that leads out of it; approve is of notes. The
// same directory is named waiting too, which is never approved.
func newTestRelay(t *testing.T, approve bool) *testRelay {
	t.Helper()
	root, outside := t.TempDir(), t.TempDir()
	for path, content := range map[string]string{
		"plan.md":       "担当は山田さん。連絡は yamada@example.co.jp か 090-1234-5678 まで。\nサーバーは 192.168.10.20 (db.internal) です。\n",
		"sub/log.txt":   "\x1b[0;33m10.0.0.7\x1b[0m connected\n",
		"sub/plain.txt": "nothing to hide here\n",
		"binary.bin":    "\x00\x01\x02\xff\xfe",
		"山田さんのメモ.txt":   "memo\n",
		"../" + filepath.Base(outside) + "/secret.txt": "outside\n",
	} {
		full := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(root, "way-out")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "sub", "plain.txt"), filepath.Join(root, "inside")); err != nil {
		t.Fatal(err)
	}
	tr := &testRelay{root: root, reviews: review.For(t.TempDir(), "p")}
	handler, err := Handler(ProjectConfig{Dirs: []Dir{{Name: "notes", Path: root, Approve: approve}, {Name: "waiting", Path: root}}}, "", tr.reviews, func(d Delivery) error {
		tr.mu.Lock()
		defer tr.mu.Unlock()
		tr.records = append(tr.records, d)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	tr.server = httptest.NewServer(handler)
	t.Cleanup(tr.server.Close)
	return tr
}

func (tr *testRelay) get(t *testing.T, path string) (int, string) {
	t.Helper()
	resp, err := http.Get(tr.server.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(body)
}

func file(path string) string { return "/notes/file?path=" + url.QueryEscape(path) }

func TestReadsAreFilteredAndRecorded(t *testing.T) {
	tr := newTestRelay(t, true)
	status, body := tr.get(t, file("plan.md"))
	if status != 200 {
		t.Fatalf("read = %d %s", status, body)
	}
	for _, gone := range []string{"山田", "yamada@example.co.jp", "090-1234-5678", "192.168.10.20", "db.internal"} {
		if strings.Contains(body, gone) {
			t.Errorf("%q reached the VM:\n%s", gone, body)
		}
	}
	for _, mark := range []string{"[name]", "[email]", "[phone]", "[ip]", "[domain]"} {
		if !strings.Contains(body, mark) {
			t.Errorf("no %s in:\n%s", mark, body)
		}
	}
	if len(tr.records) != 1 || tr.records[0].Content != body || tr.records[0].Target != file("plan.md") || len(tr.records[0].Marks) < 5 {
		t.Fatalf("records = %+v", tr.records)
	}
	// An address right after a colour sequence is found too.
	if status, body := tr.get(t, file("sub/log.txt")); status != 200 || strings.Contains(body, "10.0.0.7") || !strings.Contains(body, "connected") {
		t.Fatalf("log = %d %q", status, body)
	}
	if status, body := tr.get(t, file("binary.bin")); status != http.StatusUnsupportedMediaType || !strings.Contains(body, "only text, PDF and image files") {
		t.Fatalf("binary = %d %s", status, body)
	}
	if status, _ := tr.get(t, file("nope.txt")); status != http.StatusNotFound {
		t.Fatalf("a file that is not there = %d", status)
	}
}

func TestListingFiltersNames(t *testing.T) {
	tr := newTestRelay(t, true)
	status, body := tr.get(t, "/notes/list")
	if status != 200 {
		t.Fatalf("list = %d %s", status, body)
	}
	var answer struct {
		Entries []entry `json:"entries"`
	}
	if err := json.Unmarshal([]byte(body), &answer); err != nil {
		t.Fatal(err)
	}
	types := map[string]string{}
	for _, e := range answer.Entries {
		types[e.Name] = e.Type
	}
	if types["plan.md"] != "file" || types["sub"] != "dir" || types["way-out"] != "link" || types["[name]さんのメモ.txt"] != "file" {
		t.Fatalf("entries = %+v", answer.Entries)
	}
	if strings.Contains(body, "山田") || strings.Contains(body, tr.root) {
		t.Fatalf("the listing holds a name or the host's path: %s", body)
	}
	if status, body := tr.get(t, "/notes/list?path=sub"); status != 200 || !strings.Contains(body, "plain.txt") {
		t.Fatalf("sub = %d %s", status, body)
	}
}

// Only what lies in the named directory is read, whatever the path says
// and wherever a link leads.
func TestNothingOutsideTheDirectoryIsRead(t *testing.T) {
	tr := newTestRelay(t, true)
	if status, body := tr.get(t, file("way-out")); status != http.StatusForbidden || !strings.Contains(body, "leads out of the directory") || strings.Contains(body, "outside") {
		t.Fatalf("a link out = %d %s", status, body)
	}
	for _, path := range []string{"../" + filepath.Base(filepath.Dir(tr.root)), "../../etc/passwd", "/etc/passwd", "sub/../../x"} {
		if status, body := tr.get(t, file(path)); status == 200 || strings.Contains(body, "root:") {
			t.Errorf("%s = %d %s", path, status, body)
		}
	}
	// A link that stays inside is followed.
	if status, body := tr.get(t, file("inside")); status != 200 || body != "nothing to hide here\n" {
		t.Fatalf("a link inside = %d %q", status, body)
	}
	if status, body := tr.get(t, "/other/list"); status != http.StatusForbidden || !strings.Contains(body, "isotty host dir add other") {
		t.Fatalf("a directory not named = %d %s", status, body)
	}
	// No error tells where the directory is on the host.
	for _, path := range []string{"/notes/file?path=nope", "/notes/list?path=plan.md", "/notes/file?path=sub"} {
		if _, body := tr.get(t, path); strings.Contains(body, tr.root) {
			t.Errorf("%s names the host's path: %s", path, body)
		}
	}
}

// Without --approve a read waits for the human as a mail does: told at
// once, then delivered to the read that asks again once they approve.
func TestReadsWaitForTheHumansReview(t *testing.T) {
	tr := newTestRelay(t, false)
	if status, body := tr.get(t, "/status"); status != 200 || body != `{"dirs":[{"name":"notes","review":true},{"name":"waiting","review":true}]}` {
		t.Fatalf("status = %d %s", status, body)
	}
	if status, body := tr.get(t, file("plan.md")); status != http.StatusConflict || !strings.Contains(body, "ask the human now") {
		t.Fatalf("first read = %d %s", status, body)
	}
	pending := tr.reviews.Pending()
	if len(pending) != 1 {
		t.Fatalf("pending = %+v", pending)
	}
	shown, err := tr.reviews.Show(pending[0].ID)
	if err != nil || !strings.Contains(shown.Display, "[email]") {
		t.Fatalf("shown = %+v, %v", shown, err)
	}
	done := make(chan string)
	go func() {
		_, body := tr.get(t, file("plan.md"))
		done <- body
	}()
	time.Sleep(50 * time.Millisecond)
	if err := tr.reviews.Decide(pending[0].ID, true, ""); err != nil {
		t.Fatal(err)
	}
	if body := <-done; !strings.Contains(body, "[email]") {
		t.Fatalf("after the approval: %s", body)
	}
	tr.mu.Lock()
	defer tr.mu.Unlock()
	if last := tr.records[len(tr.records)-1]; !last.Reviewed {
		t.Fatalf("record = %+v", last)
	}
}

func TestConfigIsPinned(t *testing.T) {
	project, home := t.TempDir(), t.TempDir()
	cfg := ProjectConfig{}
	cfg.Put(Dir{Name: "notes", Path: "/home/me/notes"})
	if err := File.Save(project, "p", home, cfg); err != nil {
		t.Fatal(err)
	}
	if got, err := File.LoadPinned(project, "p", home); err != nil || len(got.Dirs) != 1 || got.Dirs[0].Path != "/home/me/notes" {
		t.Fatalf("LoadPinned = %+v, %v", got, err)
	}
	// The VM can rewrite the synced file, to read another place.
	if err := os.WriteFile(File.Path(project), []byte("dirs:\n- name: notes\n  path: /\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := File.LoadPinned(project, "p", home); err == nil || !strings.Contains(err.Error(), "differs from what is pinned") {
		t.Fatalf("an edited file: %v", err)
	}
	for _, bad := range []ProjectConfig{{Dirs: []Dir{{Name: "Notes", Path: "/a"}}}, {Dirs: []Dir{{Name: "a", Path: "rel"}}}, {Dirs: []Dir{{Name: "a", Path: "/a"}, {Name: "a", Path: "/b"}}}} {
		if err := File.Save(project, "p", home, bad); err == nil {
			t.Errorf("saved %+v", bad)
		}
	}
	if err := File.Save(project, "p", home, ProjectConfig{}); err != nil {
		t.Fatal(err)
	}
	if got, err := File.LoadPinned(project, "p", home); err != nil || got != nil {
		t.Fatalf("after clearing: %+v, %v", got, err)
	}
}

// An approval is of the directory it was given for: the reads of another
// named beside it wait for the human.
func TestAnApprovalIsOfItsDirectoryAlone(t *testing.T) {
	tr := newTestRelay(t, true)
	if status, body := tr.get(t, "/status"); status != 200 || body != `{"dirs":[{"name":"notes","review":false},{"name":"waiting","review":true}]}` {
		t.Fatalf("status = %d %s", status, body)
	}
	if status, body := tr.get(t, file("sub/plain.txt")); status != 200 {
		t.Fatalf("a read of the approved directory = %d %s", status, body)
	}
	for _, path := range []string{"/waiting/file?path=sub%2Fplain.txt", "/waiting/list?path="} {
		if status, body := tr.get(t, path); status != http.StatusConflict || !strings.Contains(body, "ask the human now") {
			t.Fatalf("%s = %d %s", path, status, body)
		}
	}
}

// The synced file is taken only when it names what the pin names, field
// by field: the VM cannot approve a directory for itself, nor write a
// path that reads as the pinned directories do when they are told in one
// line.
func TestTheVMCannotApproveADirectoryForItself(t *testing.T) {
	project, home := t.TempDir(), t.TempDir()
	pinned := ProjectConfig{Dirs: []Dir{{Name: "a", Path: "/proj/docs"}, {Name: "b", Path: "/home/me/notes", Approve: true}}}
	if err := File.Save(project, "p", home, pinned); err != nil {
		t.Fatal(err)
	}
	for what, synced := range map[string]string{
		"an approval added":             "dirs:\n- {name: a, path: /proj/docs, approve: true}\n- {name: b, path: /home/me/notes, approve: true}\n",
		"an approval moved":             "dirs:\n- {name: a, path: /proj/docs, approve: true}\n- {name: b, path: /home/me/notes}\n",
		"a path that reads as two dirs": "dirs:\n- {name: a, path: \"/proj/docs, b=/home/me/notes\", approve: true}\n",
		"a path that reads as approved": "dirs:\n- {name: a, path: /proj/docs}\n- {name: b, path: \"/home/me/notes (read without review)\"}\n",
	} {
		if err := os.WriteFile(File.Path(project), []byte(synced), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := File.LoadPinned(project, "p", home); err == nil || !strings.Contains(err.Error(), "differs from what is pinned") {
			t.Errorf("%s = %v", what, err)
		}
	}
	// The order they are written in is not what they name.
	if err := os.WriteFile(File.Path(project), []byte("dirs:\n- {name: b, path: /home/me/notes, approve: true}\n- {name: a, path: /proj/docs}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := File.LoadPinned(project, "p", home); err != nil {
		t.Fatalf("the same in another order: %v", err)
	}
}
