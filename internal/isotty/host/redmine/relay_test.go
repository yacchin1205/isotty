package redmine

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/unicode"

	"github.com/yazawa/isotty/internal/isotty/host/review"
	"github.com/yazawa/isotty/internal/isotty/host/reviewer"
	"github.com/yazawa/isotty/internal/isotty/host/reviewer/reviewertest"
)

const token = "ghp_1234567890abcdefghijABCDEFGHIJ123456"

// fakeRedmine answers like a Redmine with one pinned project, "infra"
// (id 7), one other project (id 9), issues, a wiki page and attachments.
// Every call is recorded.
type fakeRedmine struct {
	server *httptest.Server
	calls  []string
	keys   []string
	// elsewhere is another host the Redmine redirects to; it records the
	// key headers it is sent.
	elsewhere string
	stolen    []string
}

func newFakeRedmine(t *testing.T) *fakeRedmine {
	f := &fakeRedmine{}
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.stolen = append(f.stolen, r.Header.Get("X-Redmine-API-Key"))
		w.Write([]byte(`{"wiki_page":{"title":"Elsewhere","text":"not the Redmine's"}}`))
	}))
	t.Cleanup(other.Close)
	f.elsewhere = other.URL
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.calls = append(f.calls, r.URL.Path+"?"+r.URL.RawQuery)
		f.keys = append(f.keys, r.Header.Get("X-Redmine-API-Key"))
		base := f.server.URL
		answer := func(body string) {
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(body))
		}
		switch r.URL.Path {
		case "/users/current.json":
			answer(`{"user":{"id":1,"login":"someone","firstname":"Some","lastname":"One"}}`)
		case "/projects/infra.json":
			answer(`{"project":{"id":7,"identifier":"infra","name":"Infrastructure","description":"山田さんが運用している","default_assignee":{"id":15,"name":"Hanako Mori"},"trackers":[{"id":1,"name":"Bug"}]}}`)
		case "/projects/other.json":
			answer(`{"project":{"id":9,"identifier":"other","name":"Other"}}`)
		case "/projects/secret.json":
			w.WriteHeader(http.StatusForbidden)
		case "/issues.json":
			answer(`{"issues":[{"id":101,"project":{"id":7,"name":"Infrastructure"},"subject":"山田さんがログインできない","author":{"id":12,"name":"Taro Yamada"},"assigned_to":{"id":15,"name":"Hanako Mori"},"status":{"id":1,"name":"New"}}],"total_count":1,"offset":0,"limit":25}`)
		case "/issues/101.json":
			answer(`{"issue":{"id":101,"project":{"id":7,"name":"Infrastructure"},"subject":"山田さんがログインできない","description":"taro@example.org に連絡するか 03-1234-5678 に電話。森さんが対応する。トークンは ` + token + `","author":{"id":12,"name":"Taro Yamada"},"assigned_to":{"id":15,"name":"Hanako Mori"},"journals":[{"id":9,"user":{"id":20,"name":"Jiro Suzuki"},"updated_by":{"id":21,"name":"Ichiro Suzuki"},"notes":"山田さんの件は確認済み。","created_on":"2026-11-10T00:00:00Z","details":[{"property":"attr","name":"status_id","old_value":"1","new_value":"2"},{"property":"attr","name":"assigned_to_id","old_value":"15","new_value":"20"},{"property":"attr","name":"assigned_to_id","old_value":null,"new_value":"12"}]}],"watchers":[{"id":15,"name":"Hanako Mori"}],"attachments":[{"id":5,"filename":"log.txt","content_type":"text/plain","content_url":"` + base + `/attachments/download/5/log.txt"},{"id":6,"filename":"spec.pdf","content_type":"application/pdf","content_url":"` + base + `/attachments/download/6/spec.pdf"},{"id":8,"filename":"photo.png","content_type":"image/png","content_url":"` + base + `/attachments/download/8/photo.png"},{"id":10,"filename":"山田さんのバックアップ.zip","content_type":"application/zip","content_url":"` + base + `/attachments/download/10/backup.zip"},{"id":11,"filename":"sjis.txt","content_type":"text/plain","content_url":"` + base + `/attachments/download/11/sjis.txt"},{"id":12,"filename":"utf16.txt","content_type":"text/plain","content_url":"` + base + `/attachments/download/12/utf16.txt"},{"id":13,"filename":"nobom.txt","content_type":"text/plain","content_url":"` + base + `/attachments/download/13/nobom.txt"},{"id":14,"filename":"eucjp.txt","content_type":"text/plain","content_url":"` + base + `/attachments/download/14/eucjp.txt"},{"id":15,"filename":"moved.txt","content_type":"text/plain","content_url":"` + base + `/attachments/download/15/moved.txt"}],"children":[{"id":102,"tracker":{"id":1,"name":"Bug"},"subject":"Child elsewhere","children":[{"id":103,"subject":"Grandchild elsewhere"}]}]}}`)
		case "/issues/202.json":
			answer(`{"issue":{"id":202,"project":{"id":9,"name":"Other"},"subject":"Elsewhere","author":{"id":12,"name":"Taro Yamada"}}}`)
		case "/issues/304.json":
			answer(`{"issue":{"id":304,"project":{"id":7,"name":"Infrastructure"},"subject":"Unknown field","reviewer":{"id":3,"name":"Saburo Sato"}}}`)
		case "/issues/303.json":
			answer(`{"issue":{"id":303,"project":{"id":7,"name":"Infrastructure"},"subject":"No id","author":{"name":"Taro Yamada"}}}`)
		case "/projects/infra/wiki/index.json":
			answer(`{"wiki_pages":[{"title":"Setup","version":3,"updated_on":"2026-11-01T00:00:00Z"}]}`)
		case "/projects/infra/wiki/Setup.json":
			answer(`{"wiki_page":{"title":"Setup","text":"山田さん（taro@example.org）に聞く。","version":3,"author":{"id":12,"name":"Taro Yamada"},"attachments":[{"id":5,"filename":"log.txt","content_type":"text/plain","content_url":"` + base + `/attachments/download/5/log.txt"}]}}`)
		case "/attachments/download/5/log.txt":
			w.Header().Set("Content-Type", "text/plain")
			w.Write([]byte("山田さん <taro@example.org> が再起動した\n"))
		case "/attachments/download/11/sjis.txt":
			w.Write(encode(t, japanese.ShiftJIS, "山田さんが担当\n"))
		case "/attachments/download/12/utf16.txt":
			w.Write(encode(t, unicode.UTF16(unicode.LittleEndian, unicode.UseBOM), "連絡先 taro@example.org\n"))
		case "/attachments/download/13/nobom.txt":
			w.Write(encode(t, unicode.UTF16(unicode.LittleEndian, unicode.IgnoreBOM), "taro@example.org\n"))
		case "/attachments/download/14/eucjp.txt":
			// Bytes that both Shift_JIS and EUC-JP decode.
			w.Write(encode(t, japanese.EUCJP, "ｱ山"))
		case "/attachments/download/15/moved.txt", "/projects/infra/wiki/Moved.json":
			http.Redirect(w, r, f.elsewhere+"/stolen", http.StatusFound)
		case "/attachments/download/6/spec.pdf":
			w.Header().Set("Content-Type", "application/pdf")
			w.Write([]byte("%PDF-fake"))
		case "/attachments/download/8/photo.png":
			w.Header().Set("Content-Type", "image/png")
			w.Write([]byte("PNG-fake"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(f.server.Close)
	return f
}

// fakeTools puts poppler and tesseract stand-ins first on PATH. pdftotext
// answers a PDF of two pages, the second without a text layer; pdftoppm
// renders the page it is asked for; tesseract reads the rendered file
// back, so the output shows which page was read and how.
func fakeTools(t *testing.T) {
	dir := t.TempDir()
	scripts := map[string]string{
		"pdftotext": `[ "$1" = -layout ] && [ "$3" = - ] || exit 2
printf '山田さんの資料\f\f'`,
		"pdftoppm": `[ "$1" = -f ] && [ "$8" = -singlefile ] || exit 2
printf 'page %s' "$2" > "${10}.png"`,
		"tesseract": `[ "$2" = stdout ] && [ "$4" = jpn+eng ] || exit 2
printf '%s: 森さん 090-1234-5678\n' "$(cat "$1")"`,
	}
	for name, script := range scripts {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func encode(t *testing.T, enc encoding.Encoding, text string) []byte {
	out, err := enc.NewEncoder().Bytes([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return out
}

var testSalt = []byte("0123456789abcdef0123456789abcdef")

// person is the pseudonym the relay gives the user id under testSalt.
func person(id int) string {
	return (&Filter{salt: testSalt}).pseudonym(id)
}

type testRelay struct {
	server  *httptest.Server
	redmine *fakeRedmine
	reviews *review.Queue
	home    string
	mu      sync.Mutex
	records []Delivery
}

// newTestRelay serves the pins with their reads approved in advance, as
// most tests are about the filter; newReviewedRelay has them wait.
func newTestRelay(t *testing.T, pins ProjectConfig) *testRelay {
	pins.Approved = pins.Projects
	return newReviewedRelay(t, pins)
}

func newReviewedRelay(t *testing.T, pins ProjectConfig) *testRelay {
	home := t.TempDir()
	tr := &testRelay{redmine: newFakeRedmine(t), reviews: review.For(home, "p"), home: home}
	record := func(d Delivery) error {
		tr.mu.Lock()
		defer tr.mu.Unlock()
		tr.records = append(tr.records, d)
		return nil
	}
	handler, err := Handler(HostConfig{URL: tr.redmine.server.URL, APIKey: "key"}, pins, testSalt, "", tr.reviews, record)
	if err != nil {
		t.Fatal(err)
	}
	tr.server = httptest.NewServer(http.StripPrefix("/redmine", handler))
	t.Cleanup(tr.server.Close)
	return tr
}

func (tr *testRelay) last() Delivery {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	return tr.records[len(tr.records)-1]
}

func get(t *testing.T, url string) (int, string, string) {
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(body), resp.Header.Get("Content-Type")
}

var infraPins = ProjectConfig{Projects: []string{"infra"}}

func TestHandlerReadsThePinnedProjectsWhenAsked(t *testing.T) {
	none := func(Delivery) error { return nil }
	unreachable, err := Handler(HostConfig{URL: "http://127.0.0.1:1", APIKey: "key"}, infraPins, testSalt, "", review.For(t.TempDir(), "p"), none)
	if err != nil {
		t.Fatalf("handler for an unreachable Redmine: %v", err)
	}
	server := httptest.NewServer(http.StripPrefix("/redmine", unreachable))
	defer server.Close()
	if status, body, _ := get(t, server.URL+"/redmine/status"); status != 502 || !strings.Contains(body, "project infra") {
		t.Fatalf("status of an unreachable Redmine = %d %s", status, body)
	}

	tr := newTestRelay(t, ProjectConfig{Projects: []string{"secret"}})
	if status, body, _ := get(t, tr.server.URL+"/redmine/issues/101"); status != 502 || !strings.Contains(body, "secret does not exist or is not visible") {
		t.Fatalf("issue with an unreadable project = %d %s", status, body)
	}
	for _, key := range tr.redmine.keys {
		if key != "key" {
			t.Fatalf("a call carried key %q", key)
		}
	}
}

func TestRelayStatusAndProject(t *testing.T) {
	tr := newTestRelay(t, infraPins)
	status, body, _ := get(t, tr.server.URL+"/redmine/status")
	if status != 200 || !strings.Contains(body, `"identifier":"infra"`) || !strings.Contains(body, tr.redmine.server.URL) {
		t.Fatalf("status = %d %s", status, body)
	}
	if record := tr.last(); record.Target != "/status" || record.Content != body {
		t.Fatalf("status record = %+v", record)
	}
	status, body, _ = get(t, tr.server.URL+"/redmine/projects/infra")
	if status != 200 || !strings.Contains(body, `"description":"[name]さんが運用している"`) || !strings.Contains(body, `"default_assignee":{"name":"`+person(15)+`"}`) || !strings.Contains(body, `"trackers":[{"id":1,"name":"Bug"}]`) {
		t.Fatalf("project = %d %s", status, body)
	}
	status, body, _ = get(t, tr.server.URL+"/redmine/projects/other")
	if status != 403 || !strings.Contains(body, "not among the projects pinned") {
		t.Fatalf("unpinned project = %d %s", status, body)
	}
}

func TestRelayListsIssuesOfTheProjectOnly(t *testing.T) {
	tr := newTestRelay(t, infraPins)
	status, body, _ := get(t, tr.server.URL+"/redmine/projects/infra/issues?status_id=open&limit=5")
	if status != 200 {
		t.Fatalf("issues = %d %s", status, body)
	}
	last := tr.redmine.calls[len(tr.redmine.calls)-1]
	for _, want := range []string{"/issues.json?", "project_id=infra", "subproject_id=%21%2A", "status_id=open", "limit=5"} {
		if !strings.Contains(last, want) {
			t.Fatalf("upstream call %q lacks %q", last, want)
		}
	}
	if !strings.Contains(body, `"subject":"[name]さんがログインできない"`) || !strings.Contains(body, `"assigned_to":{"name":"`+person(15)+`"}`) {
		t.Fatalf("issues not filtered: %s", body)
	}
	status, body, _ = get(t, tr.server.URL+"/redmine/projects/infra/issues?project_id=secret")
	if status != 400 || !strings.Contains(body, "project_id is not accepted") {
		t.Fatalf("foreign parameter = %d %s", status, body)
	}
}

func TestRelayFiltersAnIssue(t *testing.T) {
	tr := newTestRelay(t, infraPins)
	status, body, _ := get(t, tr.server.URL+"/redmine/issues/101")
	if status != 200 {
		t.Fatalf("issue = %d %s", status, body)
	}
	for _, want := range []string{
		`"author":{"name":"` + person(12) + `"}`,
		`"user":{"name":"` + person(20) + `"}`,
		`"updated_by":{"name":"` + person(21) + `"}`,
		`"watchers":[{"name":"` + person(15) + `"}]`,
		`"subject":"[name]さんがログインできない"`,
		`"description":"[email] に連絡するか [phone] に電話。[name]さんが対応する。トークンは [secret]"`,
		`"notes":"[name]さんの件は確認済み。"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("issue lacks %s:\n%s", want, body)
		}
	}
	for _, want := range []string{
		`{"name":"assigned_to_id","new_value":"` + person(20) + `","old_value":"` + person(15) + `","property":"attr"}`,
		`{"name":"assigned_to_id","new_value":"` + person(12) + `","old_value":null,"property":"attr"}`,
		`{"name":"status_id","new_value":"2","old_value":"1","property":"attr"}`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("journal details lack %s:\n%s", want, body)
		}
	}
	for _, person := range []string{`"author":{"id"`, `"assigned_to":{"id"`, `"user":{"id"`, `"updated_by":{"id"`, `"watchers":[{"id"`} {
		if strings.Contains(body, person) {
			t.Fatalf("a person keeps the user id (%s):\n%s", person, body)
		}
	}
	if !strings.Contains(body, `"children":[{"children":[{"id":103}],"id":102,"tracker":{"id":1,"name":"Bug"}}]`) {
		t.Fatalf("children not kept by number alone:\n%s", body)
	}
	for _, leaked := range []string{"Yamada", "Mori", "Suzuki", "山田", "森", "taro@", "03-1234", token, "elsewhere"} {
		if strings.Contains(body, leaked) {
			t.Fatalf("issue leaks %s:\n%s", leaked, body)
		}
	}
	if person(12) == person(15) || !strings.HasPrefix(person(12), "Person-") || len(person(12)) != len("Person-")+6 {
		t.Fatalf("pseudonyms %s %s", person(12), person(15))
	}
	// The record carries what the VM got and where it was changed.
	record := tr.last()
	if record.Target != "/issues/101" || record.Content != body {
		t.Fatalf("record = %+v", record)
	}
	kinds := map[string]bool{}
	for _, m := range record.Marks {
		kinds[m.Field+" "+m.Kind] = true
	}
	for _, want := range []string{"issue.author.name person", "issue.journals[0].user.name person", "issue.watchers[0].name person", "issue.description email", "issue.description phone", "issue.description name", "issue.description secret", "issue.subject name"} {
		if !kinds[want] {
			t.Fatalf("record marks lack %q: %+v", want, record.Marks)
		}
	}
	status, body, _ = get(t, tr.server.URL+"/redmine/issues/202")
	if status != 403 || !strings.Contains(body, "issue #202 belongs to a project that is not pinned") || strings.Contains(body, "Yamada") {
		t.Fatalf("issue of another project = %d %s", status, body)
	}
	status, body, _ = get(t, tr.server.URL+"/redmine/issues/304")
	if status != 502 || !strings.Contains(body, "issue.reviewer holds an {id, name} the filter does not know") || strings.Contains(body, "Saburo") {
		t.Fatalf("unknown {id, name} = %d %s", status, body)
	}
	status, body, _ = get(t, tr.server.URL+"/redmine/issues/303")
	if status != 502 || !strings.Contains(body, "issue.author names a person without a user id") || strings.Contains(body, "Yamada") {
		t.Fatalf("person without an id = %d %s", status, body)
	}
}

func TestMarksPointAtTheReplacements(t *testing.T) {
	f, err := NewFilter(testSalt, "")
	if err != nil {
		t.Fatal(err)
	}
	text, marks := f.Text("森さん、taro@example.org と 090-1234-5678、" + token + " を確認")
	if text != "[name]さん、[email] と [phone]、[secret] を確認" {
		t.Fatalf("text = %q", text)
	}
	runes := []rune(text)
	var got []string
	for _, m := range marks {
		got = append(got, m.Kind+"="+string(runes[m.Start:m.End]))
	}
	if strings.Join(got, " ") != "name=[name] email=[email] phone=[phone] secret=[secret]" {
		t.Fatalf("marks = %v", got)
	}
}

func TestRelayWithholdsWhatItCannotRecord(t *testing.T) {
	redmine := newFakeRedmine(t)
	handler, err := Handler(HostConfig{URL: redmine.server.URL, APIKey: "key"}, ProjectConfig{Projects: infraPins.Projects, Approved: infraPins.Projects}, testSalt, "", review.For(t.TempDir(), "p"), func(Delivery) error { return errors.New("the VM did not answer") })
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.StripPrefix("/redmine", handler))
	defer server.Close()
	status, body, _ := get(t, server.URL+"/redmine/issues/101")
	if status != 502 || !strings.Contains(body, "audit record could not be written: the VM did not answer") || strings.Contains(body, "ログイン") {
		t.Fatalf("unrecorded answer = %d %s", status, body)
	}
}

func TestRelayWiki(t *testing.T) {
	tr := newTestRelay(t, infraPins)
	status, body, _ := get(t, tr.server.URL+"/redmine/projects/infra/wiki")
	if status != 200 || !strings.Contains(body, `"title":"Setup"`) {
		t.Fatalf("wiki index = %d %s", status, body)
	}
	status, body, _ = get(t, tr.server.URL+"/redmine/projects/infra/wiki/Setup")
	if status != 200 || !strings.Contains(body, `"text":"[name]さん（[email]）に聞く。"`) || !strings.Contains(body, `"author":{"name":"`+person(12)+`"}`) {
		t.Fatalf("wiki page = %d %s", status, body)
	}
	status, _, _ = get(t, tr.server.URL+"/redmine/projects/other/wiki/Setup")
	if status != 403 {
		t.Fatalf("wiki of an unpinned project = %d", status)
	}
}

func TestRelayAttachments(t *testing.T) {
	fakeTools(t)
	tr := newTestRelay(t, infraPins)
	status, body, contentType := get(t, tr.server.URL+"/redmine/issues/101/attachments/5/download")
	if status != 200 || body != "[name]さん <[email]> が再起動した\n" || contentType != "text/plain; charset=utf-8" {
		t.Fatalf("text attachment = %d %q %s", status, body, contentType)
	}
	if record := tr.last(); record.Target != "/issues/101/attachments/5/download" || record.Content != body || len(record.Marks) != 2 {
		t.Fatalf("attachment record = %+v", record)
	}
	// The text layer of page one, OCR for page two, both filtered.
	status, body, _ = get(t, tr.server.URL+"/redmine/issues/101/attachments/6/download")
	if status != 200 || body != "[name]さんの資料\fpage 2: [name]さん [phone]\n" {
		t.Fatalf("pdf attachment = %d %q", status, body)
	}
	status, body, _ = get(t, tr.server.URL+"/redmine/issues/101/attachments/8/download")
	if status != 200 || body != "PNG-fake: [name]さん [phone]\n" {
		t.Fatalf("image attachment = %d %q", status, body)
	}
	status, body, _ = get(t, tr.server.URL+"/redmine/issues/101/attachments/10/download")
	if status != 415 || !strings.Contains(body, "attachment 10 is application/zip") || strings.Contains(body, "山田") {
		t.Fatalf("zip attachment = %d %s", status, body)
	}
	status, body, _ = get(t, tr.server.URL+"/redmine/issues/101/attachments/99/download")
	if status != 404 || !strings.Contains(body, "not listed there") {
		t.Fatalf("unlisted attachment = %d %s", status, body)
	}
	status, _, _ = get(t, tr.server.URL+"/redmine/issues/202/attachments/5/download")
	if status != 403 {
		t.Fatalf("attachment through another project's issue = %d", status)
	}
	status, body, _ = get(t, tr.server.URL+"/redmine/projects/infra/wiki/Setup/attachments/5/download")
	if status != 200 || !strings.HasPrefix(body, "[name]さん <[email]>") {
		t.Fatalf("wiki attachment = %d %q", status, body)
	}
}

func TestRelayDecodesTextAttachments(t *testing.T) {
	tr := newTestRelay(t, infraPins)
	for _, c := range []struct {
		id, status int
		want       string
	}{
		{11, 200, "[name]さんが担当\n"},
		{12, 200, "連絡先 [email]\n"},
		{13, 415, "NUL bytes"},
		{14, 415, "do not tell it apart"},
	} {
		status, body, _ := get(t, tr.server.URL+"/redmine/issues/101/attachments/"+strconv.Itoa(c.id)+"/download")
		if status != c.status || !strings.Contains(body, c.want) {
			t.Errorf("attachment %d = %d %q", c.id, status, body)
		}
		if strings.Contains(body, "taro@") || strings.Contains(body, "山田") {
			t.Errorf("attachment %d leaks: %q", c.id, body)
		}
	}
}

func TestRelayRefusesRedirects(t *testing.T) {
	tr := newTestRelay(t, infraPins)
	for _, path := range []string{"/redmine/issues/101/attachments/15/download", "/redmine/projects/infra/wiki/Moved"} {
		status, body, _ := get(t, tr.server.URL+path)
		if status != 502 || !strings.Contains(body, "redirect, which the relay does not follow") || strings.Contains(body, "Redmine's") || strings.Contains(body, tr.redmine.elsewhere) {
			t.Errorf("%s = %d %s", path, status, body)
		}
	}
	if len(tr.redmine.stolen) != 0 {
		t.Fatalf("the redirect target got %v", tr.redmine.stolen)
	}
}

func TestRelayNamesTheMissingTool(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	tr := newTestRelay(t, infraPins)
	status, body, _ := get(t, tr.server.URL+"/redmine/issues/101/attachments/6/download")
	if status != 502 || !strings.Contains(body, "pdftotext is not installed on the host") {
		t.Fatalf("pdf without poppler = %d %s", status, body)
	}
}

// waitReview polls the queue until the relay put a read before the human.
func waitReview(t *testing.T, q *review.Queue) review.Summary {
	t.Helper()
	for i := 0; i < 200; i++ {
		if pending := q.Pending(); len(pending) == 1 {
			return pending[0]
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("no read waits for review")
	return review.Summary{}
}

func TestReadWaitsForTheHumansApproval(t *testing.T) {
	tr := newReviewedRelay(t, infraPins)
	type result struct {
		status int
		body   string
	}
	done := make(chan result)
	asks(t, tr.server.URL+"/redmine/issues/101")
	go func() {
		status, body, _ := get(t, tr.server.URL+"/redmine/issues/101")
		done <- result{status, body}
	}()
	item := waitReview(t, tr.reviews)
	shown, err := tr.reviews.Show(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	// The whole of what the VM gets is before the human, the fields
	// isotty-redmine does not print among them, with the pseudonyms.
	for _, want := range []string{"id: 101", "確認済み", "name: " + person(12), "watchers:", "old_value:", "content_url:"} {
		if !strings.Contains(shown.Display, want) {
			t.Fatalf("display lacks %q:\n%s", want, shown.Display)
		}
	}
	if len(tr.records) != 0 {
		t.Fatalf("recorded before approval: %+v", tr.records)
	}
	if err := tr.reviews.Hide("確認済み"); err != nil {
		t.Fatal(err)
	}
	if shown, _ := tr.reviews.Show(item.ID); strings.Contains(shown.Display, "確認済み") || !strings.Contains(shown.Display, "[hidden]") {
		t.Fatalf("the hidden word shows: %q", shown.Display)
	}
	if err := tr.reviews.Decide(item.ID, true, ""); err != nil {
		t.Fatal(err)
	}
	got := <-done
	if got.status != 200 || strings.Contains(got.body, "確認済み") || !strings.Contains(got.body, "[hidden]") {
		t.Fatalf("read = %d %s", got.status, got.body)
	}
	if last := tr.last(); len(tr.records) != 1 || !last.Reviewed || last.Content != got.body {
		t.Fatalf("records = %+v", tr.records)
	}
	// A word hidden once is hidden in every later answer, the status too.
	if _, body, _ := get(t, tr.server.URL+"/redmine/status"); strings.Contains(body, "確認済み") {
		t.Fatalf("status = %s", body)
	}
}

func TestWithheldReadReachesTheVMAsARefusal(t *testing.T) {
	tr := newReviewedRelay(t, infraPins)
	done := make(chan int)
	asks(t, tr.server.URL+"/redmine/projects/infra/wiki/Setup")
	go func() {
		status, _, _ := get(t, tr.server.URL+"/redmine/projects/infra/wiki/Setup")
		done <- status
	}()
	item := waitReview(t, tr.reviews)
	if err := tr.reviews.Decide(item.ID, false, ""); err != nil {
		t.Fatal(err)
	}
	if status := <-done; status != http.StatusForbidden {
		t.Fatalf("status = %d", status)
	}
	if last := tr.last(); len(tr.records) != 1 || !last.Withheld || last.Content != "" {
		t.Fatalf("records = %+v", tr.records)
	}
}

func TestReadNotYetReviewedTellsTheVMToAsk(t *testing.T) {
	saved := reviewWait
	reviewWait = 50 * time.Millisecond
	t.Cleanup(func() { reviewWait = saved })
	tr := newReviewedRelay(t, infraPins)
	status, body, _ := get(t, tr.server.URL+"/redmine/issues/101/attachments/5/download")
	if status != http.StatusConflict || !strings.Contains(body, "isotty review") {
		t.Fatalf("read = %d %s", status, body)
	}
	// Read again before the human decided, it waits and is told to ask again.
	if status, body, _ := get(t, tr.server.URL+"/redmine/issues/101/attachments/5/download"); status != http.StatusConflict || !strings.Contains(body, "has not decided") {
		t.Fatalf("second read = %d %s", status, body)
	}
	// The same read joins the item still waiting, and gets the decision.
	done := make(chan int)
	reviewWait = 5 * time.Second
	go func() {
		status, _, _ := get(t, tr.server.URL+"/redmine/issues/101/attachments/5/download")
		done <- status
	}()
	item := waitReview(t, tr.reviews)
	time.Sleep(50 * time.Millisecond)
	if err := tr.reviews.Decide(item.ID, true, ""); err != nil {
		t.Fatal(err)
	}
	if status := <-done; status != 200 {
		t.Fatalf("status = %d", status)
	}
}

// Every read but the status waits; the status holds only what the human
// pinned.
func TestEveryReadButTheStatusWaitsForReview(t *testing.T) {
	saved := reviewWait
	reviewWait = 20 * time.Millisecond
	t.Cleanup(func() { reviewWait = saved })
	tr := newReviewedRelay(t, infraPins)
	if status, body, _ := get(t, tr.server.URL+"/redmine/status"); status != 200 {
		t.Fatalf("status = %d %s", status, body)
	}
	for _, path := range []string{"/projects/infra", "/projects/infra/issues", "/issues/101", "/projects/infra/wiki", "/projects/infra/wiki/Setup", "/issues/101/attachments/5/download"} {
		if status, body, _ := get(t, tr.server.URL+"/redmine"+path); status != http.StatusConflict {
			t.Errorf("%s = %d %s", path, status, body)
		}
	}
}

// With a reviewer on the host, what it finds nothing personal in reaches
// the VM without the human, and the rest waits for them with its score.
func TestReviewerPassesWhatItFindsNothingIn(t *testing.T) {
	tr := newReviewedRelay(t, infraPins)
	var shown string
	reviewertest.LocalJev(t, tr.home, 0.36, func(state string) float64 {
		shown = state
		if strings.Contains(state, "確認済み") {
			return 0.9
		}
		return 0.1
	})
	status, body, _ := get(t, tr.server.URL+"/redmine/projects/infra/wiki")
	if status != 200 || !strings.Contains(body, "Setup") {
		t.Fatalf("wiki index = %d %s", status, body)
	}
	if last := tr.last(); last.Reviewer != reviewer.LocalJev || last.Score != 0.1 || last.Reviewed {
		t.Fatalf("record = %+v", last)
	}
	if len(tr.reviews.Pending()) != 0 {
		t.Fatal("a passed read waits")
	}
	// What the reviewer passed the human did not approve: the same read
	// is the reviewer's to judge again.
	shown = ""
	if status, _, _ := get(t, tr.server.URL+"/redmine/projects/infra/wiki"); status != 200 || shown == "" || tr.last().ApprovedBefore {
		t.Fatalf("the same read again = %d, the reviewer was shown %q, record = %+v", status, shown, tr.last())
	}

	done := make(chan int)
	asks(t, tr.server.URL+"/redmine/issues/101")
	go func() {
		status, _, _ := get(t, tr.server.URL+"/redmine/issues/101")
		done <- status
	}()
	item := waitReview(t, tr.reviews)
	// The reviewer saw "..." for the pseudonyms.
	if !strings.Contains(shown, "id: 101") || !strings.Contains(shown, "name: ...") || strings.Contains(shown, "Person-") {
		t.Fatalf("the reviewer was shown:\n%s", shown)
	}
	if shown, err := tr.reviews.Show(item.ID); err != nil || !strings.HasPrefix(shown.Note, "local-jev 0.90 in ") || !strings.Contains(shown.Display, "id: 101") {
		t.Fatalf("note = %q, %v", shown.Note, err)
	}
	if err := tr.reviews.Decide(item.ID, true, ""); err != nil {
		t.Fatal(err)
	}
	if status := <-done; status != 200 {
		t.Fatalf("status = %d", status)
	}
	if last := tr.last(); !last.Reviewed || last.Reviewer != reviewer.LocalJev || last.Score != 0.9 {
		t.Fatalf("record = %+v", last)
	}
}

// A reviewer that does not answer leaves every read to the human.
func TestReviewerThatDoesNotAnswerLeavesTheReadToTheHuman(t *testing.T) {
	saved := reviewWait
	reviewWait = 50 * time.Millisecond
	t.Cleanup(func() { reviewWait = saved })
	tr := newReviewedRelay(t, infraPins)
	threshold := 0.36
	if err := reviewer.Save(tr.home, reviewer.Config{Reviewers: []reviewer.Reviewer{{Name: reviewer.LocalJev, URL: "http://127.0.0.1:1", Model: "m", Threshold: &threshold, Timeout: reviewer.DefaultTimeout}}}); err != nil {
		t.Fatal(err)
	}
	if status, body, _ := get(t, tr.server.URL+"/redmine/projects/infra/wiki"); status != http.StatusConflict {
		t.Fatalf("read = %d %s", status, body)
	}
	item := waitReview(t, tr.reviews)
	if shown, err := tr.reviews.Show(item.ID); err != nil || !strings.Contains(shown.Note, "local-jev could not judge") {
		t.Fatalf("note = %q, %v", shown.Note, err)
	}
	if len(tr.records) != 0 {
		t.Fatalf("records = %+v", tr.records)
	}
	// The human's approval is recorded without a score: there was none.
	done := make(chan int)
	reviewWait = 5 * time.Second
	go func() {
		status, _, _ := get(t, tr.server.URL+"/redmine/projects/infra/wiki")
		done <- status
	}()
	time.Sleep(50 * time.Millisecond)
	if err := tr.reviews.Decide(item.ID, true, ""); err != nil {
		t.Fatal(err)
	}
	if status := <-done; status != 200 {
		t.Fatalf("status = %d", status)
	}
	if last := tr.last(); !last.Reviewed || last.Reviewer != "" || last.Score != 0 {
		t.Fatalf("record = %+v", last)
	}
}

// asks reads once as the VM does first: the answer is put before the human
// and the read is told so at once.
func asks(t *testing.T, url string) {
	t.Helper()
	if status, body, _ := get(t, url); status != http.StatusConflict || !strings.Contains(body, "ask the human now") {
		t.Fatalf("first read = %d %s", status, body)
	}
}

// An approval is of the project it was given for: the reads of another
// pinned beside it wait for the human, an issue of it among them, which
// is asked for by its number alone.
func TestAnApprovalIsOfItsProjectAlone(t *testing.T) {
	tr := newReviewedRelay(t, ProjectConfig{Projects: []string{"infra", "other"}, Approved: []string{"infra"}})
	status, body, _ := get(t, tr.server.URL+"/redmine/status")
	if status != 200 || !strings.Contains(body, `"identifier":"infra","name":"Infrastructure","review":false`) || !strings.Contains(body, `"identifier":"other","name":"Other","review":true`) {
		t.Fatalf("status = %d %s", status, body)
	}
	for _, path := range []string{"/projects/infra", "/issues/101", "/issues/101/attachments/5/download"} {
		if status, body, _ := get(t, tr.server.URL+"/redmine"+path); status != 200 {
			t.Errorf("%s of the approved project = %d %s", path, status, body)
		}
	}
	for _, path := range []string{"/projects/other", "/issues/202"} {
		if status, body, _ := get(t, tr.server.URL+"/redmine"+path); status != http.StatusConflict || !strings.Contains(body, "ask the human now") {
			t.Errorf("%s of the other project = %d %s", path, status, body)
		}
	}
}
