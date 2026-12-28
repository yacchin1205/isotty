package gmail

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/http/httptest"
	"net/mail"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yazawa/isotty/internal/isotty/host/googleuser"
	"github.com/yazawa/isotty/internal/isotty/host/review"
	"github.com/yazawa/isotty/internal/isotty/host/reviewer"
	"github.com/yazawa/isotty/internal/isotty/host/reviewer/reviewertest"
	"golang.org/x/text/encoding/japanese"
)

const (
	me   = "me@example.com"
	work = "work@example.com"
)

var testSalt = bytes.Repeat([]byte{7}, 32)

// one is the config of a project that pins the account me; draft and
// approve are of every label.
func one(labels []string, draft, approve bool) ProjectConfig {
	account := AccountConfig{Account: me, Labels: labels}
	if draft {
		account.Drafts = labels
	}
	if approve {
		account.Approved = labels
	}
	return ProjectConfig{Accounts: []AccountConfig{account}}
}

func TestParseProjectConfig(t *testing.T) {
	cfg, err := File.Parse([]byte("accounts:\n- account: me@example.com\n  labels: [isotty/問い合わせ]\n- account: work@example.com\n  labels: [a, b]\n  drafts: [b]\n"))
	if err != nil || len(cfg.Accounts) != 2 || len(cfg.Accounts[0].Drafts) != 0 || !slices.Equal(cfg.Accounts[1].Drafts, []string{"b"}) {
		t.Fatalf("two accounts = %+v, %v", cfg, err)
	}
	// The config of when a project had one account.
	cfg, err = File.Parse([]byte("account: me@example.com\nlabels: [a]\ndrafts: [a]\n"))
	if err != nil || !reflect.DeepEqual(cfg.Canonical(), one([]string{"a"}, true, false).Canonical()) {
		t.Fatalf("the former config = %+v, %v", cfg, err)
	}
	// What an earlier isotty wrote for every label of an account at once
	// is read and not heeded, in either form of the config.
	for _, old := range []string{"account: me@example.com\nlabels: [a]\napprove: true\ndraft: true\n", "accounts:\n- {account: me@example.com, labels: [a], approve: true, draft: true}\n"} {
		if cfg, err := File.Parse([]byte(old)); err != nil || !reflect.DeepEqual(cfg.Canonical(), one([]string{"a"}, false, false).Canonical()) {
			t.Fatalf("%q = %+v, %v", old, cfg, err)
		}
	}
	for _, bad := range []string{
		"labels: [a]\n",
		"account: me@example.com\n",
		"account: me@example.com\nlabels: [a, a]\n",
		"account: ../x@y\nlabels: [a]\n",
		"accounts: []\n",
		"accounts:\n- account: me@example.com\n",
		"accounts:\n- {account: me@example.com, labels: [a]}\n- {account: me@example.com, labels: [b]}\n",
		"accounts:\n- {account: me@example.com, labels: [a]}\napproved: [a]\n",
		"accounts:\n- {account: me@example.com, labels: [a], approved: [b]}\n",
		"accounts:\n- {account: me@example.com, labels: [a], drafts: [b]}\n",
		"accounts:\n- {account: me@example.com, labels: [a], aprove: true}\n",
	} {
		if _, err := File.Parse([]byte(bad)); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestPinnedConfig(t *testing.T) {
	home, project := t.TempDir(), t.TempDir()
	cfg := one([]string{"b", "a"}, false, false)
	cfg.Put(AccountConfig{Account: work, Labels: []string{"c"}})
	if err := File.Save(project, "hash", home, cfg); err != nil {
		t.Fatal(err)
	}
	got, err := File.LoadPinned(project, "hash", home)
	if err != nil || got == nil || len(got.Accounts) != 2 {
		t.Fatalf("LoadPinned = %v, %v", got, err)
	}
	for what, synced := range map[string]string{
		"widened labels":             "accounts:\n- {account: me@example.com, labels: [a, b, c]}\n- {account: work@example.com, labels: [c]}\n",
		"an account more":            "accounts:\n- {account: me@example.com, labels: [a, b]}\n- {account: work@example.com, labels: [c]}\n- {account: x@example.com, labels: [c]}\n",
		"approval of another":        "accounts:\n- {account: me@example.com, labels: [a, b]}\n- {account: work@example.com, labels: [c], approved: [c]}\n",
		"labels of the two switched": "accounts:\n- {account: me@example.com, labels: [c]}\n- {account: work@example.com, labels: [a, b]}\n",
	} {
		if err := os.WriteFile(File.Path(project), []byte(synced), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := File.LoadPinned(project, "hash", home); err == nil || !strings.Contains(err.Error(), "differs") {
			t.Errorf("%s = %v", what, err)
		}
	}
	if err := File.Save(project, "hash", home, ProjectConfig{}); err != nil {
		t.Fatal(err)
	}
	if got, err := File.LoadPinned(project, "hash", home); got != nil || err != nil {
		t.Fatalf("after clear = %v, %v", got, err)
	}
	// A project pinned when it had one account goes on without the human.
	former := []byte("account: me@example.com\nlabels: [a]\n")
	for _, path := range []string{File.Path(project), File.PinPath(home, "hash")} {
		if err := os.WriteFile(path, former, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := File.LoadPinned(project, "hash", home); err != nil || got == nil || !reflect.DeepEqual(got.Canonical(), one([]string{"a"}, false, false).Canonical()) {
		t.Fatalf("the former pin = %v, %v", got, err)
	}
}

// fakeGoogle is the token endpoint and the mailbox.
type fakeGoogle struct {
	t        *testing.T
	server   *httptest.Server
	mu       sync.Mutex
	queries  []url.Values
	threads  map[string]thread
	refresh  int
	disabled bool
	drafts   []map[string]string
	// current is the access token Gmail takes; revoked refuses it and the
	// refresh token both.
	current string
	revoked bool
	// work are the threads of the mailbox of the account work, and
	// workDrafts what was written there.
	work       map[string]thread
	workDrafts []map[string]string
}

func encode(data []byte) string {
	return base64.URLEncoding.EncodeToString(data)
}

func newFakeGoogle(t *testing.T) *fakeGoogle {
	f := &fakeGoogle{t: t, threads: map[string]thread{}, current: "access"}
	f.server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.server.Close)
	old := apiBase
	apiBase = f.server.URL + "/gmail/v1/users/me"
	t.Cleanup(func() { apiBase = old })
	return f
}

func (f *fakeGoogle) account() googleuser.Account {
	return googleuser.Account{Address: me, ClientID: "id", ClientSecret: "s", AuthURI: "https://accounts.example/auth", TokenURI: f.server.URL + "/token", RefreshToken: "refresh", Scopes: append([]string{"openid"}, Scopes...)}
}

// load is how Handler gets the accounts.
func (f *fakeGoogle) load(address string) (googleuser.Account, error) {
	account := f.account()
	if address == work {
		account.Address, account.RefreshToken = work, "refresh-work"
	}
	return account, nil
}

func (f *fakeGoogle) serve(w http.ResponseWriter, req *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if req.URL.Path == "/token" && req.FormValue("refresh_token") == "refresh-work" {
		fmt.Fprint(w, `{"access_token":"access-work","expires_in":3600}`)
		return
	}
	if f.work != nil && req.Header.Get("Authorization") == "Bearer access-work" {
		mailbox := &fakeGoogle{t: f.t, threads: f.work, current: "access-work"}
		mailbox.serve(w, req)
		f.workDrafts = append(f.workDrafts, mailbox.drafts...)
		return
	}
	if req.URL.Path == "/token" {
		req.ParseForm()
		if req.Form.Get("refresh_token") != "refresh" || f.revoked {
			w.WriteHeader(400)
			fmt.Fprint(w, `{"error":"invalid_grant","error_description":"Token has been expired or revoked."}`)
			return
		}
		f.refresh++
		fmt.Fprintf(w, `{"access_token":%q,"expires_in":3600}`, f.current)
		return
	}
	if req.Header.Get("Authorization") != "Bearer "+f.current || f.revoked {
		w.WriteHeader(401)
		return
	}
	if f.disabled {
		w.WriteHeader(403)
		fmt.Fprint(w, `{"error":{"code":403,"message":"Gmail API has not been used","details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"SERVICE_DISABLED","metadata":{"activationUrl":"https://console.developers.google.com/apis/api/gmail.googleapis.com/overview?project=1"}}]}}`)
		return
	}
	path := strings.TrimPrefix(req.URL.Path, "/gmail/v1/users/me")
	switch {
	case path == "/drafts" && req.Method == http.MethodPost:
		var in struct {
			Message map[string]string `json:"message"`
		}
		if err := json.NewDecoder(req.Body).Decode(&in); err != nil {
			w.WriteHeader(400)
			return
		}
		f.drafts = append(f.drafts, in.Message)
		fmt.Fprint(w, `{"id":"r-123","message":{"id":"18e1"}}`)
	case path == "/profile":
		fmt.Fprintf(w, `{"emailAddress":%q}`, me)
	case path == "/labels":
		fmt.Fprint(w, `{"labels":[{"id":"INBOX","name":"INBOX"},{"id":"Label_1","name":"isotty/問い合わせ"},{"id":"Label_2","name":"private"}]}`)
	case path == "/threads":
		f.queries = append(f.queries, req.URL.Query())
		var ids []string
		for id, th := range f.threads {
			for _, m := range th.Messages {
				if contains(m.LabelIDs, req.URL.Query().Get("labelIds")) {
					ids = append(ids, fmt.Sprintf(`{"id":%q}`, id))
					break
				}
			}
		}
		fmt.Fprintf(w, `{"threads":[%s]}`, strings.Join(ids, ","))
	case strings.HasPrefix(path, "/threads/"):
		th, ok := f.threads[strings.TrimPrefix(path, "/threads/")]
		if !ok {
			w.WriteHeader(404)
			fmt.Fprint(w, `{"error":{"code":404,"message":"Requested entity was not found."}}`)
			return
		}
		json.NewEncoder(w).Encode(th)
	case strings.Contains(path, "/attachments/"):
		fmt.Fprintf(w, `{"data":%q}`, encode([]byte("添付の本文: 090-1234-5678 に連絡")))
	default:
		w.WriteHeader(404)
	}
}

func contains(ids []string, id string) bool {
	for _, x := range ids {
		if x == id {
			return true
		}
	}
	return false
}

func textPart(id, charset string, body []byte) part {
	p := part{PartID: id, MimeType: "text/plain", Headers: []header{{"Content-Type", "text/plain; charset=" + charset}}}
	p.Body.Data = encode(body)
	return p
}

func inquiry() thread {
	// Gmail gives text parts in UTF-8 whatever charset they declare.
	body := []byte("お世話になっております。株式会社ABCの山田と申します。\n見積もりをお願いします。電話は 03-1234-5678 です。\n")
	first := message{ID: "18d1", ThreadID: "18c1", LabelIDs: []string{"INBOX", "Label_1"}, InternalDate: "1765000000000"}
	first.Payload = part{PartID: "", MimeType: "multipart/mixed", Headers: []header{
		{"From", "=?UTF-8?B?" + base64.StdEncoding.EncodeToString([]byte("山田 太郎")) + "?= <Taro@Example.org>"},
		{"To", me},
		{"Cc", "Hanako <hanako@example.org>, taro@example.org"},
		{"Subject", "=?UTF-8?B?" + base64.StdEncoding.EncodeToString([]byte("見積もりのお願い")) + "?="},
		{"Message-ID", "<q1@example.org>"},
	}, Parts: []part{
		textPart("0", "ISO-2022-JP", body),
		{PartID: "1", MimeType: "text/plain", Filename: "memo.txt", Headers: []header{{"Content-Type", "text/plain; charset=utf-8"}}},
		{PartID: "2", MimeType: "application/zip", Filename: "data.zip"},
	}}
	first.Payload.Parts[1].Body.AttachmentID = "changing-id"
	first.Payload.Parts[1].Body.Size = 40
	reply := message{ID: "18d2", ThreadID: "18c1", LabelIDs: []string{"SENT"}, InternalDate: "1765000600000"}
	reply.Payload = part{MimeType: "text/html", Headers: []header{
		{"From", "Me <" + me + ">"}, {"To", "taro@example.org"}, {"Subject", "Re: 見積もりのお願い"},
		{"Content-Type", "text/html; charset=UTF-8"},
	}}
	reply.Payload.Body.Data = encode([]byte("<html><head><style>p{}</style></head><body><p>承知しました &amp; 確認します</p><div>me@example.com</div></body></html>"))
	return thread{ID: "18c1", Messages: []message{first, reply}}
}

type testRelay struct {
	google     *fakeGoogle
	server     *httptest.Server
	deliveries []Delivery
	home       string
	failRecord bool
	reviews    *review.Queue
}

func newTestRelay(t *testing.T) *testRelay {
	return newTestRelayWith(t, false)
}

func newTestRelayWith(t *testing.T, draft bool) *testRelay {
	return newTestRelayReviewed(t, draft, true)
}

func newTestRelayReviewed(t *testing.T, draft, approve bool) *testRelay {
	return newTestRelayOf(t, one([]string{"isotty/問い合わせ"}, draft, approve))
}

func newTestRelayOf(t *testing.T, cfg ProjectConfig) *testRelay {
	home := t.TempDir()
	tr := &testRelay{google: newFakeGoogle(t), reviews: review.For(home, "p"), home: home}
	tr.google.threads["18c1"] = inquiry()
	private := message{ID: "18d9", ThreadID: "18c9", LabelIDs: []string{"Label_2"}}
	tr.google.threads["18c9"] = thread{ID: "18c9", Messages: []message{private}}
	handler, err := Handler(tr.google.load, cfg, testSalt, "", tr.reviews, func(d Delivery) error {
		if tr.failRecord {
			return errors.New("disk full")
		}
		tr.deliveries = append(tr.deliveries, d)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	tr.server = httptest.NewServer(handler)
	t.Cleanup(tr.server.Close)
	return tr
}

func get(t *testing.T, url string) (int, string) {
	t.Helper()
	resp, err := http.Get(url)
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

func TestRelayListsThreadsUnderThePinnedLabel(t *testing.T) {
	tr := newTestRelay(t)
	status, body := get(t, tr.server.URL+"/threads?q="+url.QueryEscape("is:unread"))
	if status != 200 {
		t.Fatalf("list = %d %s", status, body)
	}
	var answer struct {
		Threads []threadSummary `json:"threads"`
	}
	if err := json.Unmarshal([]byte(body), &answer); err != nil {
		t.Fatal(err)
	}
	if len(answer.Threads) != 1 || answer.Threads[0].ID != "18c1" || answer.Threads[0].Subject != "見積もりのお願い" || answer.Threads[0].Messages != 2 {
		t.Fatalf("threads = %+v", answer.Threads)
	}
	from := answer.Threads[0].From
	if len(from) != 1 || !strings.HasPrefix(from[0], "Person-") || strings.Contains(body, "Taro") || strings.Contains(body, "山田") {
		t.Fatalf("from = %v in %s", from, body)
	}
	q := tr.google.queries[0]
	if q.Get("labelIds") != "Label_1" || q.Get("q") != "is:unread" {
		t.Fatalf("Gmail was asked %v", q)
	}
	if len(tr.deliveries) != 1 || tr.deliveries[0].Content != body {
		t.Fatalf("deliveries = %+v", tr.deliveries)
	}
	for _, m := range tr.deliveries[0].Marks {
		if !strings.HasPrefix(m.Field, "threads[0].") {
			t.Fatalf("mark %+v is not numbered", m)
		}
	}
	if status, body := get(t, tr.server.URL+"/threads?label=private"); status != 403 || !strings.Contains(body, "not among the labels pinned") {
		t.Fatalf("unpinned label = %d %s", status, body)
	}
	if status, _ := get(t, tr.server.URL+"/threads?labelIds=Label_2"); status != 400 {
		t.Fatalf("labelIds passed through = %d", status)
	}
}

func TestRelayFiltersAThread(t *testing.T) {
	tr := newTestRelay(t)
	status, body := get(t, tr.server.URL+"/threads/18c1")
	if status != 200 {
		t.Fatalf("view = %d %s", status, body)
	}
	var th threadView
	if err := json.Unmarshal([]byte(body), &th); err != nil {
		t.Fatal(err)
	}
	first, reply := th.Messages[0], th.Messages[1]
	sender := first.From[0]
	if !strings.HasPrefix(sender, "Person-") || first.To[0] != "Me" || len(first.Cc) != 2 || first.Cc[1] != sender {
		t.Fatalf("people = from %v to %v cc %v", first.From, first.To, first.Cc)
	}
	if reply.From[0] != "Me" || reply.To[0] != sender {
		t.Fatalf("the reply's people = %v %v", reply.From, reply.To)
	}
	if !strings.Contains(first.Body, "見積もりをお願いします") || !strings.Contains(first.Body, "[phone]") || strings.Contains(first.Body, "03-1234-5678") || strings.Contains(first.Body, "山田") || !strings.Contains(first.Body, "[name]") {
		t.Fatalf("body = %q", first.Body)
	}
	if reply.Body != "承知しました & 確認します\n[email]" {
		t.Fatalf("html body = %q", reply.Body)
	}
	if len(first.Labels) != 1 || first.Labels[0] != "isotty/問い合わせ" || len(reply.Labels) != 0 {
		t.Fatalf("labels = %v %v", first.Labels, reply.Labels)
	}
	if len(first.Attachments) != 2 || first.Attachments[0].Part != "1" || first.Attachments[0].Filename != "memo.txt" {
		t.Fatalf("attachments = %+v", first.Attachments)
	}
	for _, leak := range []string{"example.org", "Hanako", "taro"} {
		if strings.Contains(strings.ToLower(body), strings.ToLower(leak)) {
			t.Fatalf("%s leaked: %s", leak, body)
		}
	}
	var fields []string
	for _, m := range tr.deliveries[0].Marks {
		fields = append(fields, m.Field+":"+m.Kind)
	}
	joined := strings.Join(fields, " ")
	for _, want := range []string{"messages[0].from[0]:person", "messages[0].body:phone", "messages[1].body:email"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("marks %s lack %s", joined, want)
		}
	}
}

func TestRelayRefusesThreadsOutsideTheLabels(t *testing.T) {
	tr := newTestRelay(t)
	if status, body := get(t, tr.server.URL+"/threads/18c9"); status != 403 || !strings.Contains(body, "carries none of the labels") {
		t.Fatalf("private thread = %d %s", status, body)
	}
	if status, _ := get(t, tr.server.URL+"/threads/18c9/messages/18d9/parts/1"); status != 403 {
		t.Fatalf("attachment of a private thread = %d", status)
	}
	if status, _ := get(t, tr.server.URL+"/threads/abc"); status != 404 {
		t.Fatalf("unknown thread = %d", status)
	}
	if status, _ := get(t, tr.server.URL+"/threads/..%2Flabels"); status != 400 {
		t.Fatalf("a path for an id = %d", status)
	}
	if len(tr.deliveries) != 0 {
		t.Fatalf("refusals were delivered: %+v", tr.deliveries)
	}
}

func TestRelayAttachments(t *testing.T) {
	tr := newTestRelay(t)
	status, body := get(t, tr.server.URL+"/threads/18c1/messages/18d1/parts/1")
	if status != 200 || body != "添付の本文: [phone] に連絡" {
		t.Fatalf("text attachment = %d %q", status, body)
	}
	if status, body := get(t, tr.server.URL+"/threads/18c1/messages/18d1/parts/2"); status != 415 || !strings.Contains(body, "application/zip") {
		t.Fatalf("zip = %d %s", status, body)
	}
	if status, _ := get(t, tr.server.URL+"/threads/18c1/messages/18d1/parts/0"); status != 404 {
		t.Fatalf("the body as an attachment = %d", status)
	}
	if status, _ := get(t, tr.server.URL+"/threads/18c1/messages/18d9/parts/1"); status != 404 {
		t.Fatalf("a message of another thread = %d", status)
	}
}

func TestRelayWithholdsWhatItCannotRecord(t *testing.T) {
	tr := newTestRelay(t)
	tr.failRecord = true
	if status, body := get(t, tr.server.URL+"/threads/18c1"); status != 502 || !strings.Contains(body, "audit record") || strings.Contains(body, "見積") {
		t.Fatalf("unrecorded = %d %s", status, body)
	}
}

func TestTokensAreReused(t *testing.T) {
	tr := newTestRelay(t)
	get(t, tr.server.URL+"/threads/18c1")
	get(t, tr.server.URL+"/threads/18c1")
	if tr.google.refresh != 1 {
		t.Fatalf("refreshed %d times", tr.google.refresh)
	}
}

func TestRelayWithholdsABodyThatIsNotUTF8(t *testing.T) {
	tr := newTestRelay(t)
	th := tr.google.threads["18c1"]
	sjis, err := japanese.ShiftJIS.NewEncoder().Bytes([]byte("山田です"))
	if err != nil {
		t.Fatal(err)
	}
	th.Messages[0].Payload.Parts[0] = textPart("0", "Shift_JIS", sjis)
	if status, body := get(t, tr.server.URL+"/threads/18c1"); status != 502 || !strings.Contains(body, "not UTF-8") {
		t.Fatalf("Shift_JIS body = %d %s", status, body)
	}
}

func TestDecodeCharsetOfAttachments(t *testing.T) {
	sjis, err := japanese.ShiftJIS.NewEncoder().Bytes([]byte("見積書"))
	if err != nil {
		t.Fatal(err)
	}
	p := &part{Headers: []header{{"Content-Type", "text/plain; charset=Shift_JIS"}}}
	if text, err := decodeCharset(p, sjis); err != nil || text != "見積書" {
		t.Fatalf("Shift_JIS = %q, %v", text, err)
	}
	p.Headers[0].Value = "text/plain; charset=ISO-2022-JP"
	if _, err := decodeCharset(p, []byte("見積書")); err == nil {
		t.Fatal("UTF-8 read as ISO-2022-JP passed")
	}
	p.Headers[0].Value = "text/plain"
	if _, err := decodeCharset(p, sjis); err == nil {
		t.Fatal("Shift_JIS without a charset passed")
	}
}

func post(t *testing.T, url, body string) (int, string) {
	t.Helper()
	resp, err := http.Post(url, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	answer, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(answer)
}

func draftBody(t *testing.T, text string) string {
	data, err := json.Marshal(map[string]string{"body": text})
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// parseDraft reads back the message the relay gave Gmail.
func parseDraft(t *testing.T, raw string) (*mail.Message, string) {
	t.Helper()
	data, err := base64.URLEncoding.DecodeString(raw)
	if err != nil {
		t.Fatal(err)
	}
	m, err := mail.ReadMessage(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := io.ReadAll(m.Body)
	if err != nil {
		t.Fatal(err)
	}
	body, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(string(encoded), "\r\n", ""))
	if err != nil {
		t.Fatal(err)
	}
	return m, string(body)
}

func TestDraftsNeedToBeAllowed(t *testing.T) {
	tr := newTestRelay(t)
	if status, body := post(t, tr.server.URL+"/threads/18c1/drafts", draftBody(t, "x")); status != 403 || !strings.Contains(body, "--draft") {
		t.Fatalf("draft without --draft = %d %s", status, body)
	}
	if len(tr.google.drafts) != 0 || len(tr.deliveries) != 0 {
		t.Fatalf("drafts %v, deliveries %v", tr.google.drafts, tr.deliveries)
	}
}

func TestDraftRepliesToTheSender(t *testing.T) {
	tr := newTestRelayWith(t, true)
	_, view := get(t, tr.server.URL+"/threads/18c1")
	var th threadView
	if err := json.Unmarshal([]byte(view), &th); err != nil {
		t.Fatal(err)
	}
	sender := th.Messages[0].From[0]
	text := sender + " 様\n\nお問い合わせありがとうございます。"
	status, body := post(t, tr.server.URL+"/threads/18c1/drafts", draftBody(t, text))
	if status != 200 {
		t.Fatalf("draft = %d %s", status, body)
	}
	var answer draftAnswer
	if err := json.Unmarshal([]byte(body), &answer); err != nil {
		t.Fatal(err)
	}
	if answer.Draft != "r-123" || answer.To != sender || answer.Subject != "Re: 見積もりのお願い" {
		t.Fatalf("answer = %+v", answer)
	}
	if len(tr.google.drafts) != 1 || tr.google.drafts[0]["threadId"] != "18c1" {
		t.Fatalf("drafts = %v", tr.google.drafts)
	}
	m, reply := parseDraft(t, tr.google.drafts[0]["raw"])
	to, err := m.Header.AddressList("To")
	if err != nil || len(to) != 1 || to[0].Address != "Taro@Example.org" || to[0].Name != "山田 太郎" {
		t.Fatalf("To = %v, %v", to, err)
	}
	subject, err := new(mime.WordDecoder).DecodeHeader(m.Header.Get("Subject"))
	if err != nil || subject != "Re: 見積もりのお願い" {
		t.Fatalf("Subject = %q, %v", subject, err)
	}
	if m.Header.Get("From") != me || m.Header.Get("In-Reply-To") != "<q1@example.org>" || m.Header.Get("References") != "<q1@example.org>" {
		t.Fatalf("headers = %v", m.Header)
	}
	// The body goes as the VM wrote it: no name is put back in it.
	if reply != sender+" 様\r\n\r\nお問い合わせありがとうございます。" {
		t.Fatalf("body = %q", reply)
	}
	last := tr.deliveries[len(tr.deliveries)-1]
	if !last.Draft || last.Content != text || last.Target != "/threads/18c1/drafts" {
		t.Fatalf("record = %+v", last)
	}
}

func TestDraftFollowsReplyTo(t *testing.T) {
	tr := newTestRelayWith(t, true)
	th := tr.google.threads["18c1"]
	th.Messages[0].Payload.Headers = append(th.Messages[0].Payload.Headers, header{"Reply-To", "Support <support@example.org>"})
	if status, body := post(t, tr.server.URL+"/threads/18c1/drafts", draftBody(t, "承知しました")); status != 200 {
		t.Fatalf("draft = %d %s", status, body)
	}
	m, _ := parseDraft(t, tr.google.drafts[0]["raw"])
	if to, err := m.Header.AddressList("To"); err != nil || to[0].Address != "support@example.org" {
		t.Fatalf("To = %v, %v", to, err)
	}
}

func TestDraftRefusals(t *testing.T) {
	tr := newTestRelayWith(t, true)
	mine := message{ID: "18d5", ThreadID: "18c5", LabelIDs: []string{"Label_1"}}
	mine.Payload.Headers = []header{{"From", me}, {"To", "x@example.org"}}
	tr.google.threads["18c5"] = thread{ID: "18c5", Messages: []message{mine}}
	if status, _ := post(t, tr.server.URL+"/threads/18c5/drafts", draftBody(t, "x")); status != 409 {
		t.Fatalf("only my own messages = %d", status)
	}
	if status, _ := post(t, tr.server.URL+"/threads/18c9/drafts", draftBody(t, "x")); status != 403 {
		t.Fatalf("a thread outside the labels = %d", status)
	}
	if status, _ := post(t, tr.server.URL+"/threads/18c1/drafts", `{"body":"  "}`); status != 400 {
		t.Fatalf("empty body = %d", status)
	}
	tr.failRecord = true
	if status, _ := post(t, tr.server.URL+"/threads/18c1/drafts", draftBody(t, "x")); status != 502 {
		t.Fatalf("unrecorded draft = %d", status)
	}
	if len(tr.google.drafts) != 0 {
		t.Fatalf("drafts were written: %v", tr.google.drafts)
	}
}

func TestCheckPointsAtTheAPIsActivation(t *testing.T) {
	f := newFakeGoogle(t)
	f.disabled = true
	if err := Check(f.account(), nil); err == nil || !strings.Contains(err.Error(), "enable it at https://console.developers.google.com/apis/api/gmail.googleapis.com/overview?project=1") {
		t.Fatalf("Check = %v", err)
	}
	f.disabled = false
	if err := Check(f.account(), []string{"isotty/問い合わせ"}); err != nil {
		t.Fatal(err)
	}
	if err := Check(f.account(), []string{"nowhere"}); err == nil || !strings.Contains(err.Error(), "no label nowhere") {
		t.Fatalf("missing label = %v", err)
	}
	stale := f.account()
	stale.RefreshToken = "stale"
	if err := Check(stale, nil); err == nil || !strings.Contains(err.Error(), "login` again") {
		t.Fatalf("revoked = %v", err)
	}
}

// twoAccounts is a relay of two accounts whose mailboxes hold a thread of
// the same id. Only work's reads were approved, and only it takes drafts.
func twoAccounts(t *testing.T) *testRelay {
	cfg := one([]string{"isotty/問い合わせ"}, false, false)
	cfg.Put(AccountConfig{Account: work, Labels: []string{"private"}, Drafts: []string{"private"}, Approved: []string{"private"}})
	tr := newTestRelayOf(t, cfg)
	theirs := message{ID: "18d1", ThreadID: "18c1", LabelIDs: []string{"Label_2"}, InternalDate: "1765000000000"}
	theirs.Payload.Headers = []header{{"From", "taro@example.org"}, {"To", work}, {"Subject", "Work"}}
	// The human wrote from the other account of theirs last.
	mine := message{ID: "18d2", ThreadID: "18c1", InternalDate: "1765000600000"}
	mine.Payload.Headers = []header{{"From", me}, {"To", "taro@example.org"}, {"Subject", "Re: Work"}}
	tr.google.work = map[string]thread{"18c1": {ID: "18c1", Messages: []message{theirs, mine}}}
	return tr
}

// A read names the account, gets that account's thread, and follows what
// the human said of that account.
func TestEachAccountIsReadOnItsOwn(t *testing.T) {
	tr := twoAccounts(t)
	status, body := get(t, tr.server.URL+"/threads/18c1?account="+work)
	var th threadView
	if err := json.Unmarshal([]byte(body), &th); status != 200 || err != nil || len(th.Messages) != 2 || th.Messages[0].Subject != "Work" {
		t.Fatalf("work's thread = %d %s", status, body)
	}
	// Both addresses are the human's, and a person is the same in either.
	if th.Messages[0].To[0] != meMark || th.Messages[1].From[0] != meMark {
		t.Errorf("the human is not Me in %s", body)
	}
	sender := th.Messages[0].From[0]
	if tr.deliveries[0].Target != "/threads/18c1?account="+work {
		t.Errorf("recorded as %s", tr.deliveries[0].Target)
	}
	if status, body := get(t, tr.server.URL+"/threads/18c1?account="+me); status != 409 {
		t.Fatalf("me's thread did not wait for review: %d %s", status, body)
	}
	pending := tr.reviews.Pending()
	if len(pending) != 1 || !strings.Contains(pending[0].Target, me) {
		t.Fatalf("pending = %+v", pending)
	}
	if shown, err := tr.reviews.Show(pending[0].ID); err != nil || !strings.Contains(shown.Display, sender) || !strings.Contains(shown.Display, "見積もり") {
		t.Fatalf("shown = %+v, %v", shown, err)
	}
	// A label is the account's own.
	if status, body := get(t, tr.server.URL+"/threads?label=private&account="+me); status != 403 || !strings.Contains(body, "--account "+me) {
		t.Errorf("work's label in me = %d %s", status, body)
	}
	if status, body := get(t, tr.server.URL+"/threads?account="+work); status != 200 || !strings.Contains(body, `"subject":"Work"`) || strings.Contains(body, "見積もり") {
		t.Errorf("work's list = %d %s", status, body)
	}
}

func TestAReadOfSeveralAccountsNamesOne(t *testing.T) {
	tr := twoAccounts(t)
	for _, path := range []string{"/threads", "/threads/18c1", "/threads/18c1/messages/18d1/parts/1"} {
		if status, body := get(t, tr.server.URL+path); status != 400 || !strings.Contains(body, me+", "+work) {
			t.Errorf("%s = %d %s", path, status, body)
		}
	}
	if status, body := get(t, tr.server.URL+"/threads?account=x@example.com"); status != 403 || !strings.Contains(body, "gmail add --account x@example.com") {
		t.Errorf("an account not pinned = %d %s", status, body)
	}
	if status, _ := post(t, tr.server.URL+"/threads/18c1/drafts", draftBody(t, "x")); status != 400 {
		t.Errorf("a draft in no account = %d", status)
	}
	if len(tr.google.queries) != 0 || len(tr.deliveries) != 0 {
		t.Errorf("Gmail was asked %v, recorded %v", tr.google.queries, tr.deliveries)
	}
}

func TestADraftIsWrittenInTheAccountNamed(t *testing.T) {
	tr := twoAccounts(t)
	if status, body := post(t, tr.server.URL+"/threads/18c1/drafts?account="+me, draftBody(t, "x")); status != 403 || !strings.Contains(body, "--account "+me+" --label") || !strings.Contains(body, "--draft") {
		t.Fatalf("a draft in me = %d %s", status, body)
	}
	if status, body := post(t, tr.server.URL+"/threads/18c1/drafts?account="+work, draftBody(t, "x")); status != 200 {
		t.Fatalf("a draft in work = %d %s", status, body)
	}
	if len(tr.google.drafts) != 0 || len(tr.google.workDrafts) != 1 {
		t.Fatalf("drafts = %v, %v", tr.google.drafts, tr.google.workDrafts)
	}
	// It replies to the sender, not to the human's own other address.
	m, _ := parseDraft(t, tr.google.workDrafts[0]["raw"])
	if m.Header.Get("From") != work || !strings.Contains(m.Header.Get("To"), "taro@example.org") {
		t.Fatalf("headers = %v", m.Header)
	}
}

// An account the host cannot serve, logged out say, is told so, and the
// other is read all the same.
func TestAnAccountNotServedLeavesTheOther(t *testing.T) {
	cfg := one([]string{"isotty/問い合わせ"}, false, true)
	cfg.Put(AccountConfig{Account: work, Labels: []string{"private"}})
	f := newFakeGoogle(t)
	load := func(address string) (googleuser.Account, error) {
		if address == work {
			return googleuser.Account{}, errors.New("work is logged out")
		}
		return f.load(address)
	}
	handler, err := Handler(load, cfg, testSalt, "", review.For(t.TempDir(), "p"), func(Delivery) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	defer server.Close()
	if status, body := get(t, server.URL+"/threads?account="+work); status != 502 || !strings.Contains(body, "work is logged out") {
		t.Errorf("the account logged out = %d %s", status, body)
	}
	if status, body := get(t, server.URL+"/threads?account="+me); status != 200 {
		t.Errorf("the other = %d %s", status, body)
	}
	status, body := get(t, server.URL+"/status")
	if status != 200 || !strings.Contains(body, `"labels":[{"name":"isotty/問い合わせ","review":false,"draft":false}]`) || !strings.Contains(body, `"error":"work is logged out"`) {
		t.Errorf("status = %d %s", status, body)
	}
}

// A count tells how many threads and messages there are and when each
// thread last got one, and nothing a mail says, so it does not wait for
// the review the list of the same threads waits for.
func TestRelayCountsThreadsWithoutReview(t *testing.T) {
	tr := newTestRelayReviewed(t, false, false)
	if status, body := get(t, tr.server.URL+"/threads?q="+url.QueryEscape("is:unread")); status != 409 {
		t.Fatalf("the list did not wait for review: %d %s", status, body)
	}
	status, body := get(t, tr.server.URL+"/count?q="+url.QueryEscape("is:unread"))
	var answer struct {
		Threads []map[string]any `json:"threads"`
	}
	if err := json.Unmarshal([]byte(body), &answer); status != 200 || err != nil || len(answer.Threads) != 1 {
		t.Fatalf("count = %d %s, %v", status, body, err)
	}
	counted := answer.Threads[0]
	if len(counted) != 3 || counted["id"] != "18c1" || counted["messages"] != float64(2) || counted["date"] == "" {
		t.Fatalf("a thread's count = %v", counted)
	}
	if strings.Contains(body, "見積") || strings.Contains(body, "Person-") {
		t.Fatalf("the count quotes a mail: %s", body)
	}
	if q := tr.google.queries[len(tr.google.queries)-1]; q.Get("labelIds") != "Label_1" || q.Get("q") != "is:unread" {
		t.Fatalf("Gmail was asked %v", q)
	}
	if len(tr.reviews.Pending()) != 1 {
		t.Fatalf("only the list waits: %+v", tr.reviews.Pending())
	}
	if len(tr.deliveries) != 1 || tr.deliveries[0].Content != body || tr.deliveries[0].Target != "/count?q=is%3Aunread" || tr.deliveries[0].Reviewed {
		t.Fatalf("deliveries = %+v", tr.deliveries)
	}
	if status, body := get(t, tr.server.URL+"/count?label=private"); status != 403 || !strings.Contains(body, "is not among the labels pinned") {
		t.Fatalf("a count under a label not pinned = %d %s", status, body)
	}
	tr.failRecord = true
	if status, body := get(t, tr.server.URL+"/count"); status != 502 || !strings.Contains(body, "audit record") {
		t.Fatalf("a count that is not recorded = %d %s", status, body)
	}
}

// The VM's client reads the accounts, and passes the one it is given.
func TestClientNamesTheAccount(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 not available")
	}
	tr := twoAccounts(t)
	script := filepath.Join(t.TempDir(), "isotty-gmail")
	if err := os.WriteFile(script, []byte(strings.ReplaceAll(clientScript, "http://127.0.0.1:__ISOTTY_GATEWAY_PORT__/gmail", tr.server.URL)), 0o755); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) string {
		cmd := exec.Command("python3", append([]string{"-I", script}, args...)...)
		cmd.Stdin = strings.NewReader("a reply")
		out, _ := cmd.CombinedOutput()
		return string(out)
	}
	for _, c := range []struct{ args, want string }{
		{"status", "account: me@example.com\n  labels:\n    isotty/問い合わせ  review: every read waits until the human approves it in `isotty review` on the host  drafts: not allowed"},
		{"status", "account: work@example.com\n  labels:\n    private  review: none  drafts: allowed"},
		{"list", "several accounts are pinned for this VM; name one with --account: me@example.com, work@example.com"},
		{"list --account work@example.com", "| Work |"},
		{"view 18c1 --account work@example.com", "## Work"},
		{"draft 18c1 --body-file - --account work@example.com", "draft r-123 written"},
		{"view 18c1 --account me@example.com", "waits for the human's review"},
		{"count --account me@example.com", "1 threads, 2 messages\n| thread | date | messages |\n|---|---|---|\n| 18c1 | "},
		{"count", "several accounts are pinned for this VM; name one with --account"},
	} {
		if out := run(strings.Fields(c.args)...); !strings.Contains(out, c.want) {
			t.Errorf("%s printed %q, want %q", c.args, out, c.want)
		}
	}
}

func TestRelayRenewsARefusedToken(t *testing.T) {
	tr := newTestRelay(t)
	get(t, tr.server.URL+"/threads/18c1")
	tr.google.current = "access-2"
	if status, body := get(t, tr.server.URL+"/threads/18c1"); status != 200 {
		t.Fatalf("after the token changed = %d %s", status, body)
	}
	if tr.google.refresh != 2 {
		t.Fatalf("refreshed %d times", tr.google.refresh)
	}
}

func TestRelaySaysTheConsentIsGone(t *testing.T) {
	tr := newTestRelay(t)
	get(t, tr.server.URL+"/threads/18c1")
	tr.google.revoked = true
	status, body := get(t, tr.server.URL+"/threads/18c1")
	if status != 502 || !strings.Contains(body, "revoked or has expired") || !strings.Contains(body, "google-user login") {
		t.Fatalf("after revoking = %d %s", status, body)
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
	tr := newTestRelayReviewed(t, false, false)
	type result struct {
		status int
		body   string
	}
	done := make(chan result)
	asks(t, tr.server.URL+"/threads/18c1")
	go func() {
		status, body := get(t, tr.server.URL+"/threads/18c1")
		done <- result{status, body}
	}()
	item := waitReview(t, tr.reviews)
	shown, err := tr.reviews.Show(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(shown.Display, "見積もり") || !strings.Contains(shown.Display, "Person-") {
		t.Fatalf("display = %q", shown.Display)
	}
	if len(tr.deliveries) != 0 {
		t.Fatalf("recorded before approval: %+v", tr.deliveries)
	}
	if err := tr.reviews.Hide("見積もり"); err != nil {
		t.Fatal(err)
	}
	if shown, _ := tr.reviews.Show(item.ID); strings.Contains(shown.Display, "見積もり") || !strings.Contains(shown.Display, "[hidden]") {
		t.Fatalf("the hidden word shows: %q", shown.Display)
	}
	if err := tr.reviews.Decide(item.ID, true, ""); err != nil {
		t.Fatal(err)
	}
	got := <-done
	if got.status != 200 || strings.Contains(got.body, "見積もり") || !strings.Contains(got.body, "[hidden]") {
		t.Fatalf("read = %d %s", got.status, got.body)
	}
	if len(tr.deliveries) != 1 || !tr.deliveries[0].Reviewed || tr.deliveries[0].Content != got.body {
		t.Fatalf("deliveries = %+v", tr.deliveries)
	}
	if len(tr.reviews.Pending()) != 0 {
		t.Fatal("the decided read still waits")
	}
}

func TestWithheldReadReachesTheVMAsARefusal(t *testing.T) {
	tr := newTestRelayReviewed(t, false, false)
	done := make(chan int)
	asks(t, tr.server.URL+"/threads?label="+url.QueryEscape("isotty/問い合わせ"))
	go func() {
		status, _ := get(t, tr.server.URL+"/threads?label="+url.QueryEscape("isotty/問い合わせ"))
		done <- status
	}()
	item := waitReview(t, tr.reviews)
	if err := tr.reviews.Decide(item.ID, false, ""); err != nil {
		t.Fatal(err)
	}
	if status := <-done; status != http.StatusForbidden {
		t.Fatalf("status = %d", status)
	}
	if len(tr.deliveries) != 1 || !tr.deliveries[0].Withheld || tr.deliveries[0].Content != "" {
		t.Fatalf("deliveries = %+v", tr.deliveries)
	}
}

func TestReadNotYetReviewedTellsTheVMToAsk(t *testing.T) {
	saved := reviewWait
	reviewWait = 50 * time.Millisecond
	t.Cleanup(func() { reviewWait = saved })
	tr := newTestRelayReviewed(t, false, false)
	status, body := get(t, tr.server.URL+"/threads/18c1")
	if status != http.StatusConflict || !strings.Contains(body, "isotty review") {
		t.Fatalf("read = %d %s", status, body)
	}
	// Read again before the human decided, it waits and is told to ask again.
	if status, body := get(t, tr.server.URL+"/threads/18c1"); status != http.StatusConflict || !strings.Contains(body, "has not decided") {
		t.Fatalf("second read = %d %s", status, body)
	}
	// The same read joins the item still waiting, and gets the decision.
	done := make(chan int)
	reviewWait = 5 * time.Second
	go func() {
		status, _ := get(t, tr.server.URL+"/threads/18c1")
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
	if len(tr.reviews.Pending()) != 0 {
		t.Fatalf("pending = %+v", tr.reviews.Pending())
	}
}

func TestStatusAndDraftsDoNotWaitForReview(t *testing.T) {
	tr := newTestRelayReviewed(t, true, false)
	status, body := get(t, tr.server.URL+"/status")
	if status != 200 || !strings.Contains(body, `"review":true`) {
		t.Fatalf("status = %d %s", status, body)
	}
}

// With a reviewer on the host, a thread it finds nothing personal in
// reaches the VM without the human.
func TestReviewerPassesAThreadItFindsNothingIn(t *testing.T) {
	tr := newTestRelayReviewed(t, false, false)
	var shown string
	reviewertest.LocalJev(t, tr.home, 0.36, func(state string) float64 { shown = state; return 0.2 })
	status, body := get(t, tr.server.URL+"/threads/18c1")
	if status != 200 {
		t.Fatalf("read = %d %s", status, body)
	}
	// The reviewer saw "..." for the pseudonyms, which the VM gets as they
	// are.
	if strings.Contains(shown, "Person-") || !strings.Contains(shown, "from: ...") {
		t.Fatalf("the reviewer was shown:\n%s", shown)
	}
	if !strings.Contains(body, "Person-") {
		t.Fatalf("the VM got: %s", body)
	}
	if len(tr.deliveries) != 1 || tr.deliveries[0].Reviewer != reviewer.LocalJev || tr.deliveries[0].Score != 0.2 || tr.deliveries[0].Reviewed {
		t.Fatalf("deliveries = %+v", tr.deliveries)
	}
	if len(tr.reviews.Pending()) != 0 {
		t.Fatal("a passed read waits")
	}
}

// asks reads once as the VM does first: the answer is put before the human
// and the read is told so at once.
func asks(t *testing.T, url string) {
	t.Helper()
	if status, body := get(t, url); status != http.StatusConflict || !strings.Contains(body, "ask the human now") {
		t.Fatalf("first read = %d %s", status, body)
	}
}

// An approval is of the label it was given for: a thread under it, and a
// list of such threads, wait for no review, while a thread under another
// label of the account, and a list that takes one in, wait for the human.
// So does a thread under both, and a list of the approved label that
// holds it.
func TestAnApprovalIsOfItsLabelAlone(t *testing.T) {
	tr := newTestRelayOf(t, ProjectConfig{Accounts: []AccountConfig{{Account: me, Labels: []string{"isotty/問い合わせ", "private"}, Approved: []string{"private"}}}})
	if status, body := get(t, tr.server.URL+"/status"); status != 200 || !strings.Contains(body, `"labels":[{"name":"isotty/問い合わせ","review":true,"draft":false},{"name":"private","review":false,"draft":false}]`) {
		t.Fatalf("status = %d %s", status, body)
	}
	for _, path := range []string{"/threads/18c9", "/threads?label=private"} {
		if status, body := get(t, tr.server.URL+path); status != 200 {
			t.Errorf("%s of the approved label = %d %s", path, status, body)
		}
	}
	for _, path := range []string{"/threads/18c1", "/threads", "/threads?label=" + url.QueryEscape("isotty/問い合わせ")} {
		if status, body := get(t, tr.server.URL+path); status != 409 || !strings.Contains(body, "ask the human now") {
			t.Errorf("%s = %d %s", path, status, body)
		}
	}
	tr.google.threads["18ca"] = thread{ID: "18ca", Messages: []message{
		{ID: "18da", ThreadID: "18ca", LabelIDs: []string{"Label_1"}},
		{ID: "18db", ThreadID: "18ca", LabelIDs: []string{"Label_2"}},
	}}
	for _, path := range []string{"/threads/18ca", "/threads?label=private"} {
		if status, body := get(t, tr.server.URL+path); status != 409 || !strings.Contains(body, "ask the human now") {
			t.Errorf("%s, with a thread under both labels = %d %s", path, status, body)
		}
	}
}

// Drafts are of the label they were allowed for: a thread under it takes
// one, a thread under another label of the account does not, nor one
// under both.
func TestDraftsAreOfTheirLabelAlone(t *testing.T) {
	tr := newTestRelayOf(t, ProjectConfig{Accounts: []AccountConfig{{Account: me, Labels: []string{"isotty/問い合わせ", "private"}, Drafts: []string{"isotty/問い合わせ"}}}})
	if status, body := get(t, tr.server.URL+"/status"); status != 200 || !strings.Contains(body, `"labels":[{"name":"isotty/問い合わせ","review":true,"draft":true},{"name":"private","review":true,"draft":false}]`) {
		t.Fatalf("status = %d %s", status, body)
	}
	if status, body := post(t, tr.server.URL+"/threads/18c1/drafts", draftBody(t, "x")); status != 200 {
		t.Fatalf("a draft under the label that takes them = %d %s", status, body)
	}
	theirs := message{ID: "18d9", ThreadID: "18c9", LabelIDs: []string{"Label_2"}}
	theirs.Payload.Headers = []header{{"From", "taro@example.org"}, {"To", me}, {"Subject", "Private"}}
	tr.google.threads["18c9"] = thread{ID: "18c9", Messages: []message{theirs}}
	both := theirs
	both.ID, both.ThreadID, both.LabelIDs = "18da", "18ca", []string{"Label_1", "Label_2"}
	tr.google.threads["18ca"] = thread{ID: "18ca", Messages: []message{both}}
	for _, id := range []string{"18c9", "18ca"} {
		if status, body := post(t, tr.server.URL+"/threads/"+id+"/drafts", draftBody(t, "x")); status != 403 || !strings.Contains(body, "does not take them") {
			t.Errorf("a draft in %s = %d %s", id, status, body)
		}
	}
}
