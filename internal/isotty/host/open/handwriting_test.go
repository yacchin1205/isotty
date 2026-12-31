package open

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// handwrite asks the file server about what was written by hand on rel,
// as the viewer page does.
func handwrite(t *testing.T, files *Files, method, rel, query, contentType string, body []byte) (int, []byte, string) {
	t.Helper()
	req, err := http.NewRequest(method, "http://"+files.listener.Addr().String()+"/"+files.token+"/handwriting/"+rel+query, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, data, resp.Header.Get("Content-Type")
}

// What the human writes on a file by hand comes to the server as a JPEG
// image and is kept beside the project under .isotty/handwriting: the
// picture as a file of its own, for the agent to read as an image, and a
// line of JSON naming it, with the time and the file's hash of the moment.
// It can be removed, and is kept only of a file the server shows.
func TestWhatIsWrittenByHandIsKeptBesideTheProjectForTheVM(t *testing.T) {
	project := t.TempDir()
	if err := os.MkdirAll(filepath.Join(project, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "docs", "report.md"), []byte("# Report\n\nAll good.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	files := newFiles(t, project, func() error { return nil })
	picture := append([]byte{0xff, 0xd8, 0xff, 0xe0}, []byte("a circle round the figure")...)
	kept := filepath.Join(project, ".isotty", "handwriting", "docs")
	// The picture is of the file as the page showed it, which the agent
	// has changed since.
	shown, err := fileSHA256(filepath.Join(project, "docs", "report.md"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "docs", "report.md"), []byte("# Report\n\nRewritten.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	of := "?file_sha256=" + shown

	status, answer, _ := handwrite(t, files, http.MethodPost, "docs/report.md", of, "image/jpeg", picture)
	if status != http.StatusOK {
		t.Fatalf("post = %d %s", status, answer)
	}
	var made Handwriting
	if err := json.Unmarshal(answer, &made); err != nil {
		t.Fatal(err)
	}
	list, err := os.ReadFile(filepath.Join(kept, "report.md.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"id":"` + made.ID + `"`, `"at":"`, `"file_sha256":"` + shown + `"`} {
		if !strings.Contains(string(list), want) {
			t.Fatalf("the kept line lacks %s:\n%s", want, list)
		}
	}
	if strings.Count(string(list), "\n") != 1 || !strings.HasSuffix(string(list), "\n") {
		t.Fatalf("one picture is one line:\n%q", list)
	}
	if got, err := os.ReadFile(filepath.Join(kept, "report.md", made.ID+".jpg")); err != nil || !bytes.Equal(got, picture) {
		t.Fatalf("the kept picture = %q, %v", got, err)
	}

	// The viewer is given the list, and each picture by its id.
	if status, answer, _ := handwrite(t, files, http.MethodGet, "docs/report.md", "", "", nil); status != http.StatusOK || !strings.Contains(string(answer), `"id":"`+made.ID+`"`) || !strings.Contains(string(answer), `"file_sha256":"`+made.FileSHA256+`"`) {
		t.Fatalf("get = %d %s", status, answer)
	}
	if status, answer, contentType := handwrite(t, files, http.MethodGet, "docs/report.md", "?picture="+made.ID, "", nil); status != http.StatusOK || !bytes.Equal(answer, picture) || contentType != "image/jpeg" {
		t.Fatalf("get of the picture = %d %s %q", status, contentType, answer)
	}

	// What is kept is a JPEG image, no larger than the viewer makes one.
	for name, refused := range map[string]struct {
		contentType string
		body        []byte
		want        int
	}{
		"a picture said to be another kind":      {"image/png", picture, http.StatusUnsupportedMediaType},
		"what is no JPEG, said to be one":        {"image/jpeg", []byte("<script>alert(1)</script>"), http.StatusUnsupportedMediaType},
		"a picture larger than the viewer makes": {"image/jpeg", append([]byte{0xff, 0xd8, 0xff}, make([]byte, 2<<20)...), http.StatusRequestEntityTooLarge},
	} {
		if status, answer, _ := handwrite(t, files, http.MethodPost, "docs/report.md", of, refused.contentType, refused.body); status != refused.want {
			t.Fatalf("post of %s = %d %s, want %d", name, status, answer, refused.want)
		}
	}
	// A picture is of a file, named by its hash.
	for _, query := range []string{"", "?file_sha256=old"} {
		if status, answer, _ := handwrite(t, files, http.MethodPost, "docs/report.md", query, "image/jpeg", picture); status != http.StatusBadRequest {
			t.Fatalf("post of a picture of %q = %d %s", query, status, answer)
		}
	}
	// A picture is named by an id of the list, and by no path.
	for _, id := range []string{"nope", "../report.md", ""} {
		if status, _, _ := handwrite(t, files, http.MethodDelete, "docs/report.md", "?id="+id, "", nil); status != http.StatusNotFound {
			t.Fatalf("delete of %q = %d", id, status)
		}
	}
	if status, _, _ := handwrite(t, files, http.MethodGet, "docs/report.md", "?picture=..%2Freport.md", "", nil); status != http.StatusNotFound {
		t.Fatalf("get of a picture named by a path = %d", status)
	}
	for _, rel := range []string{"docs/missing.md", "docs", "../etc/passwd"} {
		if status, _, _ := handwrite(t, files, http.MethodPost, rel, of, "image/jpeg", picture); status != http.StatusNotFound {
			t.Fatalf("post on %s = %d", rel, status)
		}
	}
	if entries, _ := os.ReadDir(filepath.Join(kept, "report.md")); len(entries) != 1 {
		t.Fatalf("%d pictures are kept, want the one", len(entries))
	}

	// Removed, nothing of it is left: the picture, its line, and with the
	// last picture of a file what held them.
	if status, answer, _ := handwrite(t, files, http.MethodDelete, "docs/report.md", "?id="+made.ID, "", nil); status != http.StatusOK {
		t.Fatalf("delete = %d %s", status, answer)
	}
	if entries, _ := os.ReadDir(kept); len(entries) != 0 {
		t.Fatalf("after the removal %v is left", entries)
	}
}

// Neither the list nor a picture is written through a link the VM planted
// where the host keeps them.
func TestHandwritingIsNotWrittenThroughLinksTheVMPlanted(t *testing.T) {
	project := t.TempDir()
	elsewhere := t.TempDir()
	for _, dir := range []string{"notes", "docs", filepath.Join(".isotty", "handwriting", "docs")} {
		if err := os.MkdirAll(filepath.Join(project, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"notes/a.txt", "docs/b.txt"} {
		if err := os.WriteFile(filepath.Join(project, name), []byte("text\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// A linked directory on the way to the list, and a linked directory
	// where a file's pictures go; both as the sync would deliver them.
	if err := os.Symlink(elsewhere, filepath.Join(project, "data")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("..", "..", "data"), filepath.Join(project, ".isotty", "handwriting", "notes")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("..", "..", "..", "data"), filepath.Join(project, ".isotty", "handwriting", "docs", "b.txt")); err != nil {
		t.Fatal(err)
	}
	files := newFiles(t, project, func() error { return nil })
	picture := []byte{0xff, 0xd8, 0xff, 0xe0}

	for _, rel := range []string{"notes/a.txt", "docs/b.txt"} {
		if status, answer, _ := handwrite(t, files, http.MethodPost, rel, "?file_sha256=sha256:"+strings.Repeat("0", 64), "image/jpeg", picture); status != http.StatusForbidden {
			t.Fatalf("post on %s = %d %s", rel, status, answer)
		}
	}
	if entries, _ := os.ReadDir(elsewhere); len(entries) != 0 {
		t.Fatalf("the host wrote through the link: %v", entries)
	}
	if _, err := os.Stat(filepath.Join(project, ".isotty", "handwriting", "docs", "b.txt.jsonl")); err == nil {
		t.Fatal("a line was kept of a picture that was not")
	}
}
