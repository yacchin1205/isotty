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

const me = "me@example.com"

var testSalt = bytes.Repeat([]byte{7}, 32)

func TestParseProjectConfig(t *testing.T) {
	if _, err := ParseProjectConfig([]byte("account: me@example.com\nlabels: [isotty/問い合わせ]\n")); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{
		"labels: [a]\n",
		"account: me@example.com\n",
		"account: me@example.com\nlabels: [a, a]\n",
		"account: ../x@y\nlabels: [a]\n",
	} {
		if _, err := ParseProjectConfig([]byte(bad)); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestPinnedConfig(t *testing.T) {
	home, project := t.TempDir(), t.TempDir()
	cfg := ProjectConfig{Account: me, Labels: []string{"b", "a"}}
	if err := Save(project, "hash", home, cfg); err != nil {
		t.Fatal(err)
	}
	got, err := LoadPinned(project, "hash", home)
	if err != nil || got == nil || got.Account != me {
		t.Fatalf("LoadPinned = %v, %v", got, err)
	}
	if err := os.WriteFile(ProjectConfigPath(project), []byte("account: me@example.com\nlabels: [a, b, c]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadPinned(project, "hash", home); err == nil || !strings.Contains(err.Error(), "differs") {
		t.Fatalf("widened labels = %v", err)
	}
	if err := Save(project, "hash", home, ProjectConfig{}); err != nil {
		t.Fatal(err)
	}
	if got, err := LoadPinned(project, "hash", home); got != nil || err != nil {
		t.Fatalf("after clear = %v, %v", got, err)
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

func (f *fakeGoogle) serve(w http.ResponseWriter, req *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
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
	home := t.TempDir()
	tr := &testRelay{google: newFakeGoogle(t), reviews: review.For(home, "p"), home: home}
	tr.google.threads["18c1"] = inquiry()
	private := message{ID: "18d9", ThreadID: "18c9", LabelIDs: []string{"Label_2"}}
	tr.google.threads["18c9"] = thread{ID: "18c9", Messages: []message{private}}
	handler, err := Handler(tr.google.account(), ProjectConfig{Account: me, Labels: []string{"isotty/問い合わせ"}, Draft: draft, Approve: approve}, testSalt, "", tr.reviews, func(d Delivery) error {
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

func TestHandlerNeedsTheGmailConsent(t *testing.T) {
	f := newFakeGoogle(t)
	account := f.account()
	account.Scopes = []string{"openid", "email"}
	if _, err := Handler(account, ProjectConfig{Account: me, Labels: []string{"a"}}, testSalt, "", review.For(t.TempDir(), "p"), nil); err == nil || !strings.Contains(err.Error(), "does not cover Gmail") {
		t.Fatalf("Handler = %v", err)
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
