package appstore

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yazawa/isotty/internal/isotty/host/review"
)

// fakeStore stands in for App Store Connect. It takes a request only with
// a token the key signed, for App Store Connect, not yet expired, and
// whose scope names that very request apart from limit, cursor and sort,
// as App Store Connect compares them.
type fakeStore struct {
	t      *testing.T
	key    Key
	server *httptest.Server
	mu     sync.Mutex
	// answers are the bodies by path; a path not there is answered 404.
	answers map[string]string
	claims  []map[string]any
}

func newFakeStore(t *testing.T) *fakeStore {
	t.Helper()
	private, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeStore{t: t, key: Key{ID: "KEY123", Private: private}, answers: map[string]string{}}
	f.server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.server.Close)
	return f
}

func (f *fakeStore) api() *API {
	api := NewAPI(f.key)
	api.base = f.server.URL
	return api
}

func (f *fakeStore) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	parts := strings.Split(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "), ".")
	if r.Method != http.MethodGet || len(parts) != 3 {
		f.t.Errorf("%s %s: not a GET with a token", r.Method, r.URL)
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	decode := func(part string) []byte {
		data, err := base64.RawURLEncoding.DecodeString(part)
		if err != nil {
			f.t.Errorf("token part: %v", err)
		}
		return data
	}
	var header map[string]string
	var claims map[string]any
	if err := json.Unmarshal(decode(parts[0]), &header); err != nil {
		f.t.Error(err)
	}
	if err := json.Unmarshal(decode(parts[1]), &claims); err != nil {
		f.t.Error(err)
	}
	signature := decode(parts[2])
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if len(signature) != 64 || !ecdsa.Verify(&f.key.Private.PublicKey, digest[:], new(big.Int).SetBytes(signature[:32]), new(big.Int).SetBytes(signature[32:])) {
		f.t.Errorf("%s: the token is not signed by the key", r.URL)
	}
	// An individual key's token: it names its user and no issuer.
	if header["alg"] != "ES256" || header["kid"] != "KEY123" || header["typ"] != "JWT" || claims["aud"] != "appstoreconnect-v1" || claims["sub"] != "user" || claims["iss"] != nil {
		f.t.Errorf("token header %v, claims %v", header, claims)
	}
	iat, exp := int64(claims["iat"].(float64)), int64(claims["exp"].(float64))
	if now := time.Now().Unix(); iat > now || exp <= now || exp-iat > 20*60 {
		f.t.Errorf("token lives from %d to %d at %d", iat, exp, now)
	}
	// The request as the scope has to name it.
	var asked []string
	for _, pair := range strings.Split(r.URL.RawQuery, "&") {
		name, value, _ := strings.Cut(pair, "=")
		name, _ = urlUnescape(name)
		value, _ = urlUnescape(value)
		if name != "" && name != "limit" && name != "cursor" && name != "sort" {
			asked = append(asked, name+"="+value)
		}
	}
	slices.Sort(asked)
	scopes, _ := claims["scope"].([]any)
	if len(scopes) != 1 {
		f.t.Errorf("%s: scope %v", r.URL, claims["scope"])
	} else {
		method, rest, _ := strings.Cut(scopes[0].(string), " ")
		path, query, _ := strings.Cut(rest, "?")
		var scoped []string
		if query != "" {
			scoped = strings.Split(query, "&")
		}
		slices.Sort(scoped)
		if method != "GET" || path != r.URL.Path || !slices.Equal(scoped, asked) {
			f.t.Errorf("the scope %q does not name the request %s", scopes[0], r.URL)
		}
	}
	f.claims = append(f.claims, claims)
	body, ok := f.answers[r.URL.Path]
	if cursor := r.URL.Query().Get("cursor"); cursor != "" {
		body, ok = f.answers[r.URL.Path+"#"+cursor]
	}
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		io.WriteString(w, `{"errors":[{"code":"NOT_FOUND","title":"The specified resource does not exist","detail":"There is no resource here"}]}`)
		return
	}
	if strings.HasPrefix(body, "403 ") {
		w.WriteHeader(http.StatusForbidden)
		body = strings.TrimPrefix(body, "403 ")
	}
	// The two forms of a product page test are not included together.
	if include := r.URL.Query().Get("include"); strings.Contains(include, "appStoreVersionExperiment,") && strings.Contains(include, "appStoreVersionExperimentV2") {
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, `{"errors":[{"code":"PARAMETER_ERROR.INVALID","title":"A parameter has an invalid value","detail":"You cannot include appStoreVersionExperiment and appStoreVersionExperimentV2 at the same time because they reference different versions of the same type."}]}`)
		return
	}
	// A relationship names its object only when the request includes it.
	if r.URL.Path == "/v1/reviewSubmissions" && r.URL.Query().Get("include") != "appStoreVersionForReview" {
		body = strings.ReplaceAll(body, `"appStoreVersionForReview":{"data":`, `"appStoreVersionForReview":{"links":`)
	}
	// The next page is the same request with a cursor.
	io.WriteString(w, strings.NewReplacer("__BASE__", f.server.URL, "__QUERY__", r.URL.RawQuery).Replace(body))
}

func urlUnescape(s string) (string, error) {
	req, err := http.NewRequest(http.MethodGet, "http://x/?"+s+"=", nil)
	if err != nil {
		return "", err
	}
	for name := range req.URL.Query() {
		return name, nil
	}
	return "", nil
}

type testRelay struct {
	store   *fakeStore
	server  *httptest.Server
	reviews *review.Queue
	mu      sync.Mutex
	records []Delivery
}

// targets are the reads recorded so far.
func (tr *testRelay) targets() []string {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	targets := make([]string, len(tr.records))
	for i, d := range tr.records {
		targets[i] = d.Target
	}
	return targets
}

func newTestRelay(t *testing.T) *testRelay {
	return newTestRelayApproving(t, false)
}

// newTestRelayApproving is a relay whose project approved what was told
// App Review in advance, or did not.
func newTestRelayApproving(t *testing.T, approve bool) *testRelay {
	t.Helper()
	tr := &testRelay{store: newFakeStore(t), reviews: review.For(t.TempDir(), "p")}
	tr.store.answers["/v1/apps"] = `{"data":[
		{"type":"apps","id":"A0","attributes":{"bundleId":"com.example.app.widget"}},
		{"type":"apps","id":"A1","attributes":{"bundleId":"com.example.app"}}],"links":{}}`
	tr.store.answers["/v1/apps/A1/appStoreVersions"] = `{"data":[
		{"type":"appStoreVersions","id":"V1","attributes":{"platform":"IOS","versionString":"2026.10.7","appVersionState":"READY_FOR_DISTRIBUTION","releaseType":"AFTER_APPROVAL","createdDate":"2026-10-07T01:00:00Z"}}],
		"links":{"next":"__BASE__/v1/apps/A1/appStoreVersions?cursor=p2&__QUERY__"}}`
	tr.store.answers["/v1/apps/A1/appStoreVersions#p2"] = `{"data":[
		{"type":"appStoreVersions","id":"V2","attributes":{"platform":"IOS","versionString":"2026.12.15","appVersionState":"WAITING_FOR_REVIEW","releaseType":"MANUAL","createdDate":"2026-12-15T02:00:00Z"}}],"links":{}}`
	tr.store.answers["/v1/appStoreVersions/V2/appStoreVersionLocalizations"] = `{"data":[
		{"type":"appStoreVersionLocalizations","id":"L2","attributes":{"locale":"ja","whatsNew":"不具合を修正しました。"}},
		{"type":"appStoreVersionLocalizations","id":"L1","attributes":{"locale":"en-US","whatsNew":"Bug fixes."}}],"links":{}}`
	tr.store.answers["/v1/appStoreVersions/V2/build"] = `{"data":{"type":"builds","id":"B1","attributes":{"version":"2026121501","processingState":"VALID","uploadedDate":"2026-12-15T01:00:00Z","expirationDate":"2027-03-15T01:00:00Z","expired":false,"buildAudienceType":"APP_STORE_ELIGIBLE"}}}`
	tr.store.answers["/v1/reviewSubmissions"] = `{"data":[
		{"type":"reviewSubmissions","id":"R0","attributes":{"platform":"IOS","state":"COMPLETE","submittedDate":"2026-10-07T03:00:00Z"},"relationships":{"appStoreVersionForReview":{"data":{"type":"appStoreVersions","id":"V1"}}}},
		{"type":"reviewSubmissions","id":"R1","attributes":{"platform":"IOS","state":"UNRESOLVED_ISSUES","submittedDate":"2026-12-15T03:00:00Z"},"relationships":{"appStoreVersionForReview":{"data":{"type":"appStoreVersions","id":"V2"}}}},
		{"type":"reviewSubmissions","id":"R2","attributes":{"platform":"IOS","state":"WAITING_FOR_REVIEW","submittedDate":"2026-12-15T05:00:00Z"},"relationships":{"appStoreVersionForReview":{"data":{"type":"appStoreVersions","id":"V2"}}}}],
		"included":[{"type":"appStoreVersions","id":"V1","attributes":{"versionString":"2026.10.7"}},{"type":"appStoreVersions","id":"V2","attributes":{"versionString":"2026.12.15"}}],"links":{}}`
	tr.store.answers["/v1/builds"] = `{"data":[{"type":"builds","id":"B1",
		"attributes":{"version":"2026121501","processingState":"VALID","uploadedDate":"2026-12-15T01:00:00Z","expired":false},
		"relationships":{"buildBetaDetail":{"data":{"type":"buildBetaDetails","id":"B1"}},"betaAppReviewSubmission":{"data":null},
			"betaGroups":{"data":[{"type":"betaGroups","id":"G2"},{"type":"betaGroups","id":"G1"}]},"appStoreVersion":{"data":{"type":"appStoreVersions","id":"V2"}}}}],
		"included":[
			{"type":"buildBetaDetails","id":"B1","attributes":{"internalBuildState":"IN_BETA_TESTING","externalBuildState":"READY_FOR_BETA_SUBMISSION"}},
			{"type":"betaGroups","id":"G1","attributes":{"name":"Team","isInternalGroup":true}},
			{"type":"betaGroups","id":"G2","attributes":{"name":"Friends","isInternalGroup":false}},
			{"type":"betaGroups","id":"G9","attributes":{"name":"Of another build","isInternalGroup":false}},
			{"type":"appStoreVersions","id":"V2","attributes":{"platform":"IOS","versionString":"2026.12.15","appVersionState":"WAITING_FOR_REVIEW"}}],"links":{}}`
	tr.store.answers["/v1/reviewSubmissions/R0/items"] = `{"data":[
		{"type":"reviewSubmissionItems","id":"I0","attributes":{"state":"APPROVED"},"relationships":{"appStoreVersion":{"data":{"type":"appStoreVersions","id":"V1"}},"appEvent":{"data":null}}}],
		"included":[{"type":"appStoreVersions","id":"V1","attributes":{"versionString":"2026.10.7"}}],"links":{}}`
	tr.store.answers["/v1/reviewSubmissions/R1/items"] = `{"data":[
		{"type":"reviewSubmissionItems","id":"I1","attributes":{"state":"REJECTED"},"relationships":{"appStoreVersion":{"data":{"type":"appStoreVersions","id":"V2"}}}},
		{"type":"reviewSubmissionItems","id":"I2","attributes":{"state":"ACCEPTED"},"relationships":{"appEvent":{"data":{"type":"appEvents","id":"E1"}}}}],
		"included":[{"type":"appStoreVersions","id":"V2","attributes":{"versionString":"2026.12.15"}}],"links":{}}`
	tr.store.answers["/v1/reviewSubmissions/R2/items"] = `{"data":[
		{"type":"reviewSubmissionItems","id":"I3","attributes":{"state":"READY_FOR_REVIEW"},"relationships":{"appStoreVersion":{"data":{"type":"appStoreVersions","id":"V2"}}}}],
		"included":[{"type":"appStoreVersions","id":"V2","attributes":{"versionString":"2026.12.15"}}],"links":{}}`
	tr.store.answers["/v1/appStoreVersions/V2/appStoreReviewDetail"] = `{"data":{"type":"appStoreReviewDetails","id":"D2",
		"attributes":{"contactFirstName":"Taro","contactLastName":"Yamada","contactPhone":"+81 90-1234-5678","contactEmail":"taro@example.com",
			"demoAccountName":"reviewer","demoAccountRequired":true,"notes":"Sign in with the demo account. Questions to taro@example.com."},
		"relationships":{"appStoreReviewAttachments":{"data":[{"type":"appStoreReviewAttachments","id":"F1"}]}}},
		"included":[{"type":"appStoreReviewAttachments","id":"F1","attributes":{"fileName":"how-to-pair.mov","fileSize":1048576}}]}`
	pins := ProjectConfig{Apps: []string{"com.example.app"}}
	pins.SetApproved("com.example.app", approve)
	handler, err := Handler(pins, tr.store.api(), "", tr.reviews, func(d Delivery) error {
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
	res, err := http.Get(tr.server.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, string(body)
}

func TestRelayReads(t *testing.T) {
	tr := newTestRelay(t)
	if status, body := tr.get(t, "/status"); status != 200 || strings.TrimSpace(body) != `{"apps":[{"bundle":"com.example.app","review":true}]}` {
		t.Fatalf("status = %d %s", status, body)
	}

	// Both pages are read, and the newest version comes first.
	status, body := tr.get(t, "/com.example.app/versions?platform=ios")
	if status != 200 || strings.Index(body, "2026.12.15") < 0 || strings.Index(body, "2026.12.15") > strings.Index(body, "2026.10.7") {
		t.Fatalf("versions = %d %s", status, body)
	}

	status, body = tr.get(t, "/com.example.app/version?platform=ios&version=2026.12.15")
	var version VersionDetail
	if err := json.Unmarshal([]byte(body), &version); status != 200 || err != nil {
		t.Fatalf("version = %d %s (%v)", status, body, err)
	}
	if version.Platform != "ios" || version.State != "WAITING_FOR_REVIEW" || version.Build == nil || version.Build.Number != "2026121501" ||
		version.Review == nil || version.Review.State != "WAITING_FOR_REVIEW" ||
		len(version.WhatsNew) != 2 || version.WhatsNew[0].Locale != "en-US" || version.WhatsNew[1].WhatsNew != "不具合を修正しました。" {
		t.Fatalf("version = %s", body)
	}

	status, body = tr.get(t, "/com.example.app/build?platform=ios&version=2026.12.15&build=2026121501")
	var build BuildDetail
	if err := json.Unmarshal([]byte(body), &build); status != 200 || err != nil {
		t.Fatalf("build = %d %s (%v)", status, body, err)
	}
	if build.ProcessingState != "VALID" || build.TestFlight == nil || build.TestFlight.Internal != "IN_BETA_TESTING" || build.TestFlight.BetaReview != nil ||
		len(build.BetaGroups) != 2 || build.BetaGroups[0] != (BetaGroup{Name: "Friends"}) || build.BetaGroups[1] != (BetaGroup{Name: "Team", Internal: true}) ||
		build.AppStoreVersion == nil || build.AppStoreVersion.Version != "2026.12.15" {
		t.Fatalf("build = %s", body)
	}

	want := []string{
		"/com.example.app/versions?platform=ios",
		"/com.example.app/version?platform=ios&version=2026.12.15",
		"/com.example.app/build?platform=ios&version=2026.12.15&build=2026121501",
	}
	if got := tr.targets(); !slices.Equal(got, want) {
		t.Fatalf("recorded %q, want %q", got, want)
	}
}

func TestRelayRefusals(t *testing.T) {
	tr := newTestRelay(t)
	asked := func() int {
		tr.store.mu.Lock()
		defer tr.store.mu.Unlock()
		return len(tr.store.claims)
	}
	for _, c := range []struct {
		path   string
		status int
		says   string
	}{
		{"/com.example.other/versions", 403, "isotty host appstore add com.example.other"},
		// The filter of App Store Connect may match more than the whole
		// bundle id; an app whose id only begins the same is not pinned.
		{"/com.example.app.widget/versions", 403, "not among the apps"},
		{"/com.example.app/versions?platform=android", 400, "platform must be"},
		{"/com.example.app/version?version=2026.12.15", 400, "platform must be"},
		{"/com.example.app/version?platform=ios&version=1/../2", 400, "version must be"},
		{"/com.example.app/build?platform=ios&version=2026.12.15", 400, "build must be"},
	} {
		before := asked()
		status, body := tr.get(t, c.path)
		if status != c.status || !strings.Contains(body, c.says) {
			t.Errorf("%s = %d %s, want %d with %q", c.path, status, body, c.status, c.says)
		}
		if asked() != before {
			t.Errorf("%s was asked of App Store Connect", c.path)
		}
	}

	tr.store.answers["/v1/apps/A1/appStoreVersions"] = `{"data":[],"links":{}}`
	if status, body := tr.get(t, "/com.example.app/version?platform=macos"); status != 404 || !strings.Contains(body, "no version of the app is on the store for macos") {
		t.Errorf("no released version = %d %s", status, body)
	}
	tr.store.answers["/v1/builds"] = `{"data":[],"links":{}}`
	if status, body := tr.get(t, "/com.example.app/build?platform=ios&version=1.0&build=7"); status != 404 || !strings.Contains(body, "no build 7 of version 1.0") {
		t.Errorf("no build = %d %s", status, body)
	}
	// What App Store Connect refuses the key is told as it said it.
	tr.store.answers["/v1/builds"] = `403 {"errors":[{"code":"FORBIDDEN_ERROR","title":"This request is forbidden","detail":"The API key in use does not allow this request"}]}`
	if status, body := tr.get(t, "/com.example.app/build?platform=ios&version=1.0&build=7"); status != 502 || !strings.Contains(body, "answered 403") || !strings.Contains(body, "does not allow this request") {
		t.Errorf("forbidden = %d %s", status, body)
	}
	if got := tr.targets(); len(got) != 0 {
		t.Errorf("a refused read was recorded: %q", got)
	}
}

// A read that cannot be recorded is not handed over.
func TestRelayHandsNothingOverUnrecorded(t *testing.T) {
	tr := newTestRelay(t)
	handler, err := Handler(ProjectConfig{Apps: []string{"com.example.app"}}, tr.store.api(), "", tr.reviews, func(Delivery) error { return os.ErrPermission })
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	defer server.Close()
	res, err := http.Get(server.URL + "/com.example.app/versions")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != 500 || strings.Contains(string(body), "2026.12.15") {
		t.Fatalf("unrecorded read = %d %s", res.StatusCode, body)
	}
}

// The submissions to App Review come the newest first, each with what it
// held and how each item fared; who submitted is not among it.
func TestSubmissions(t *testing.T) {
	tr := newTestRelay(t)
	status, body := tr.get(t, "/com.example.app/reviews?platform=ios")
	var answer struct {
		Submissions []Submission `json:"submissions"`
		Total       int          `json:"total"`
	}
	if err := json.Unmarshal([]byte(body), &answer); status != 200 || err != nil {
		t.Fatalf("reviews = %d %s (%v)", status, body, err)
	}
	if answer.Total != 3 || len(answer.Submissions) != 3 {
		t.Fatalf("reviews = %s", body)
	}
	newest, rejected, oldest := answer.Submissions[0], answer.Submissions[1], answer.Submissions[2]
	if newest.State != "WAITING_FOR_REVIEW" || newest.Version != "2026.12.15" || newest.Platform != "ios" {
		t.Errorf("the newest = %+v", newest)
	}
	if rejected.State != "UNRESOLVED_ISSUES" || len(rejected.Items) != 2 ||
		rejected.Items[0] != (SubmissionItem{Kind: "appStoreVersion", State: "REJECTED", Version: "2026.12.15"}) ||
		rejected.Items[1] != (SubmissionItem{Kind: "appEvent", State: "ACCEPTED"}) {
		t.Errorf("the rejected one = %+v", rejected)
	}
	if oldest.State != "COMPLETE" || oldest.Version != "2026.10.7" || len(oldest.Items) != 1 || oldest.Items[0].State != "APPROVED" {
		t.Errorf("the oldest = %+v", oldest)
	}
	// Each submission's items are a request of their own, so only as many
	// as asked for are read, and the rest are counted.
	status, body = tr.get(t, "/com.example.app/reviews?limit=1")
	if err := json.Unmarshal([]byte(body), &answer); status != 200 || err != nil || answer.Total != 3 || len(answer.Submissions) != 1 || answer.Submissions[0].State != "WAITING_FOR_REVIEW" {
		t.Fatalf("reviews with a limit = %d %s (%v)", status, body, err)
	}
	if status, body := tr.get(t, "/com.example.app/reviews?limit=0"); status != 400 || !strings.Contains(body, "limit must be") {
		t.Fatalf("reviews with no limit = %d %s", status, body)
	}
}

// What was told App Review waits for the human as a mail does: told at
// once, then delivered to the read that asks again once they approve. The
// notes go through the filter; who to call is told only as being there.
func TestReviewNotesWaitForTheHumansReview(t *testing.T) {
	tr := newTestRelay(t)
	const path = "/com.example.app/review-notes?platform=ios&version=2026.12.15"
	if status, body := tr.get(t, path); status != http.StatusConflict || !strings.Contains(body, "ask the human now") {
		t.Fatalf("first read = %d %s", status, body)
	}
	pending := tr.reviews.Pending()
	if len(pending) != 1 {
		t.Fatalf("pending = %+v", pending)
	}
	shown, err := tr.reviews.Show(pending[0].ID)
	if err != nil || !strings.Contains(shown.Display, "Questions to [email].") || !strings.Contains(shown.Display, "how-to-pair.mov") {
		t.Fatalf("shown = %+v, %v", shown, err)
	}
	done := make(chan string)
	go func() {
		_, body := tr.get(t, path)
		done <- body
	}()
	time.Sleep(50 * time.Millisecond)
	if err := tr.reviews.Decide(pending[0].ID, true, ""); err != nil {
		t.Fatal(err)
	}
	body := <-done
	var notes ReviewNotes
	if err := json.Unmarshal([]byte(body), &notes); err != nil {
		t.Fatalf("after the approval: %s (%v)", body, err)
	}
	if notes.Notes != "Sign in with the demo account. Questions to [email]." || !notes.DemoAccountRequired || !notes.DemoAccountSet || !notes.ContactSet ||
		len(notes.Attachments) != 1 || notes.Attachments[0] != (Attachment{Name: "how-to-pair.mov", Size: 1048576}) {
		t.Fatalf("notes = %s", body)
	}
	for _, kept := range []string{"Taro", "Yamada", "1234", "taro@example.com", "reviewer"} {
		if strings.Contains(body, kept) {
			t.Errorf("the answer holds %q: %s", kept, body)
		}
	}
	tr.mu.Lock()
	defer tr.mu.Unlock()
	last := tr.records[len(tr.records)-1]
	if !last.Reviewed || last.Target != path || !strings.Contains(last.Content, "[email]") || len(last.Marks) != 1 || last.Marks[0].Field != "notes" {
		t.Fatalf("record = %+v", last)
	}
}

// A project that approved it in advance gets it at once; the password of
// the demo account is not asked of App Store Connect either way.
func TestReviewNotesApprovedInAdvance(t *testing.T) {
	tr := newTestRelayApproving(t, true)
	if status, body := tr.get(t, "/status"); status != 200 || strings.TrimSpace(body) != `{"apps":[{"bundle":"com.example.app","review":false}]}` {
		t.Fatalf("status = %d %s", status, body)
	}
	status, body := tr.get(t, "/com.example.app/review-notes?platform=ios&version=2026.12.15")
	if status != 200 || !strings.Contains(body, "[email]") {
		t.Fatalf("notes = %d %s", status, body)
	}
	if len(tr.reviews.Pending()) != 0 {
		t.Fatal("an approved read waits for review")
	}
	tr.store.mu.Lock()
	for _, claims := range tr.store.claims {
		if scope := claims["scope"].([]any)[0].(string); strings.Contains(scope, "demoAccountPassword") {
			t.Errorf("the password was asked for: %s", scope)
		}
	}
	tr.store.mu.Unlock()
	for _, c := range []struct {
		path   string
		status int
		says   string
	}{
		{"/com.example.other/review-notes?platform=ios&version=1.0", 403, "isotty host appstore add com.example.other"},
		{"/com.example.app/review-notes?platform=ios", 400, "version must be"},
		{"/com.example.app/review-notes?platform=ios&version=9.9", 404, "no such version"},
		{"/com.example.app/review-notes?platform=ios&version=2026.10.7", 404, "nothing that was told App Review"},
	} {
		if status, body := tr.get(t, c.path); status != c.status || !strings.Contains(body, c.says) {
			t.Errorf("%s = %d %s, want %d with %q", c.path, status, body, c.status, c.says)
		}
	}
}

func TestClient(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 not available")
	}
	tr := newTestRelayApproving(t, true)
	port := strings.TrimPrefix(tr.server.URL, "http://127.0.0.1:")
	if _, err := strconv.Atoi(port); err != nil {
		t.Fatalf("test relay URL %s has no port", tr.server.URL)
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "isotty-appstore")
	// The script is mounted under /appstore by the gateway.
	client := strings.ReplaceAll(strings.ReplaceAll(clientScript, "__ISOTTY_GATEWAY_PORT__", port), port+"/appstore'", port+"'")
	if err := os.WriteFile(script, []byte(client), 0o755); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) (string, int) {
		cmd := exec.Command("python3", append([]string{"-I", script}, args...)...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		code := 0
		if exit, ok := err.(*exec.ExitError); ok {
			code = exit.ExitCode()
		} else if err != nil {
			t.Fatal(err)
		}
		return string(out), code
	}
	if out, code := run("status"); code != 0 || !strings.Contains(out, "  com.example.app  review: none\n") {
		t.Fatalf("status: %d\n%s", code, out)
	}
	if out, code := run("versions"); code != 0 || !strings.HasPrefix(out, "ios\t2026.12.15\tWAITING_FOR_REVIEW\t") {
		t.Fatalf("versions: %d\n%s", code, out)
	}
	out, code := run("version", "2026.12.15", "--platform", "ios")
	for _, want := range []string{"ios 2026.12.15: WAITING_FOR_REVIEW", "build 2026121501: VALID", "review: WAITING_FOR_REVIEW (submitted 2026-12-15T05:00:00Z)", "== What's New, ja\n不具合を修正しました。"} {
		if code != 0 || !strings.Contains(out, want) {
			t.Fatalf("version lacks %q: %d\n%s", want, code, out)
		}
	}
	out, code = run("build", "2026.12.15", "2026121501", "--platform", "ios")
	for _, want := range []string{"TestFlight internal: IN_BETA_TESTING", "beta review: none", "  Friends (external)", "  Team (internal)", "App Store version: 2026.12.15, WAITING_FOR_REVIEW"} {
		if code != 0 || !strings.Contains(out, want) {
			t.Fatalf("build lacks %q: %d\n%s", want, code, out)
		}
	}
	out, code = run("reviews", "--platform", "ios", "--limit", "2")
	for _, want := range []string{"ios\t2026.12.15\tWAITING_FOR_REVIEW\t2026-12-15T05:00:00Z", "    appStoreVersion 2026.12.15: REJECTED", "    appEvent: ACCEPTED", "2 of 3 submissions, the newest; --limit 3 for all"} {
		if code != 0 || !strings.Contains(out, want) {
			t.Fatalf("reviews lacks %q: %d\n%s", want, code, out)
		}
	}
	out, code = run("review-notes", "2026.12.15", "--platform", "ios")
	for _, want := range []string{"ios 2026.12.15: WAITING_FOR_REVIEW", "demo account: required, set", "contact: set", "attachment: how-to-pair.mov (1048576 bytes)", "Questions to [email]."} {
		if code != 0 || !strings.Contains(out, want) {
			t.Fatalf("review-notes lacks %q: %d\n%s", want, code, out)
		}
	}
	if out, code := run("status"); code != 0 || !strings.Contains(out, "review: none") {
		t.Fatalf("status of an approving project: %d\n%s", code, out)
	}
	if out, code := run("versions", "--app", "com.example.other"); code == 0 || !strings.Contains(out, "isotty host appstore add com.example.other") {
		t.Fatalf("unpinned app: %d\n%s", code, out)
	}
	if out, code := run("build", "2026.12.15", "2026121501", "--platform", "ios", "--json"); code != 0 || !strings.Contains(out, `"processing_state": "VALID"`) {
		t.Fatalf("build --json: %d\n%s", code, out)
	}
}

func TestLoadKey(t *testing.T) {
	home := t.TempDir()
	if _, err := LoadKey(home, DefaultProfile); !errors.Is(err, ErrNotEnabled) || !strings.Contains(err.Error(), "run `isotty host appstore enable` here") {
		t.Fatalf("no key: %v", err)
	}
	if _, err := LoadKey(home, "client-a"); !errors.Is(err, ErrNotEnabled) || !strings.Contains(err.Error(), "isotty host appstore enable --profile client-a") {
		t.Fatalf("no key in a named profile: %v", err)
	}
	private, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		t.Fatal(err)
	}
	p8 := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
	if err := SaveHostConfig(home, DefaultProfile, HostConfig{KeyID: "KEY123", Key: p8}); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(HostConfigPath(home, DefaultProfile)); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("the kept key: %v %v", info, err)
	}
	if key, err := LoadKey(home, DefaultProfile); err != nil || key.ID != "KEY123" || !key.Private.Equal(private) {
		t.Fatalf("the key: %+v %v", key, err)
	}
	// Each profile has its own key.
	if err := SaveHostConfig(home, "client-a", HostConfig{KeyID: "KEY456", Key: p8}); err != nil {
		t.Fatal(err)
	}
	if key, err := LoadKey(home, "client-a"); err != nil || key.ID != "KEY456" {
		t.Fatalf("the key of another profile: %+v %v", key, err)
	}
	if key, err := LoadKey(home, DefaultProfile); err != nil || key.ID != "KEY123" {
		t.Fatalf("the default profile after another: %+v %v", key, err)
	}
	if profiles, err := Profiles(home); err != nil || !slices.Equal(profiles, []string{"client-a", "default"}) {
		t.Fatalf("profiles: %v %v", profiles, err)
	}
	// Enabling again replaces the profile's key.
	if err := SaveHostConfig(home, "client-a", HostConfig{KeyID: "KEY789", Key: p8}); err != nil {
		t.Fatal(err)
	}
	if key, err := LoadKey(home, "client-a"); err != nil || key.ID != "KEY789" {
		t.Fatalf("the replaced key: %+v %v", key, err)
	}
	if err := RemoveKey(home, "client-a"); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadKey(home, "client-a"); !errors.Is(err, ErrNotEnabled) {
		t.Fatalf("the key after disable: %v", err)
	}
	if _, err := LoadKey(home, DefaultProfile); err != nil {
		t.Fatalf("the other profile after disable: %v", err)
	}
	if err := RemoveKey(home, "client-a"); !errors.Is(err, ErrNotEnabled) {
		t.Fatalf("disabling what is not enabled: %v", err)
	}
	// The name is the key's file.
	for _, name := range []string{"../x", "A", ""} {
		if err := SaveHostConfig(home, name, HostConfig{KeyID: "KEY123", Key: p8}); err == nil {
			t.Fatalf("the profile name %q was taken", name)
		}
		if _, err := LoadKey(home, name); err == nil || errors.Is(err, ErrNotEnabled) {
			t.Fatalf("the profile name %q was read: %v", name, err)
		}
	}
	if _, err := (HostConfig{KeyID: "KEY123", Key: "not a key"}).NewKey(); err == nil || !strings.Contains(err.Error(), "not a PEM file") {
		t.Fatalf("a file that is no key: %v", err)
	}
	if _, err := (HostConfig{Key: p8}).NewKey(); err == nil {
		t.Fatal("a key without its id was taken")
	}
	other, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err = x509.MarshalPKCS8PrivateKey(other)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := (HostConfig{KeyID: "KEY123", Key: string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))}).NewKey(); err == nil || !strings.Contains(err.Error(), "P-256") {
		t.Fatalf("a key of another curve: %v", err)
	}
}

// A key file inside the project would be synced into the VM.
func TestReadKeyFile(t *testing.T) {
	project, outside := t.TempDir(), t.TempDir()
	for _, dir := range []string{project, outside} {
		if err := os.WriteFile(filepath.Join(dir, "AuthKey.p8"), []byte("key"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := ReadKeyFile(project, filepath.Join(project, "AuthKey.p8")); err == nil || !strings.Contains(err.Error(), "inside the project") {
		t.Fatalf("a key file in the project: %v", err)
	}
	if data, err := ReadKeyFile(project, filepath.Join(outside, "AuthKey.p8")); err != nil || data != "key" {
		t.Fatalf("a key file outside: %q %v", data, err)
	}
}

// Enabling asks App Store Connect for the apps, which tells that it takes
// the key.
func TestCountApps(t *testing.T) {
	store := newFakeStore(t)
	store.answers["/v1/apps"] = `{"data":[{"type":"apps","id":"A1","attributes":{"bundleId":"com.example.app"}}],"links":{"next":"__BASE__/v1/apps?cursor=p2&__QUERY__"}}`
	if count, err := CountApps(t.Context(), store.api()); err != nil || count != 1 {
		t.Fatalf("count = %d %v", count, err)
	}
	store.answers["/v1/apps"] = `403 {"errors":[{"code":"NOT_AUTHORIZED","title":"Authentication credentials are missing or invalid.","detail":"Provide a properly configured and signed bearer token"}]}`
	if _, err := CountApps(t.Context(), store.api()); err == nil || !strings.Contains(err.Error(), "NOT_AUTHORIZED") {
		t.Fatalf("a refused key: %v", err)
	}
}

// The synced file is served only while it is what the host pinned: neither
// the apps nor the profile can be changed from the VM.
func TestPinnedConfig(t *testing.T) {
	project, home := t.TempDir(), t.TempDir()
	if cfg, err := File.LoadPinned(project, "hash", home); err != nil || cfg != nil {
		t.Fatalf("no config: %+v %v", cfg, err)
	}
	cfg := ProjectConfig{Profile: DefaultProfile}
	cfg.Put("com.example.b")
	cfg.Put("com.example.a")
	cfg.Put("com.example.b")
	if err := File.Save(project, "hash", home, cfg); err != nil {
		t.Fatal(err)
	}
	pinned, err := File.LoadPinned(project, "hash", home)
	if err != nil || pinned.Profile != DefaultProfile || !slices.Equal(pinned.Apps, []string{"com.example.a", "com.example.b"}) {
		t.Fatalf("pinned: %+v %v", pinned, err)
	}
	for _, edited := range []string{
		"profile: default\napps:\n- com.example.a\n- com.other.app\n",
		"profile: client-a\napps:\n- com.example.a\n- com.example.b\n",
		"profile: default\napps:\n- com.example.a\n- com.example.b\napproved:\n- com.example.a\n",
	} {
		if err := os.WriteFile(File.Path(project), []byte(edited), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := File.LoadPinned(project, "hash", home); err == nil || !strings.Contains(err.Error(), "differs from what is pinned") {
			t.Fatalf("an edited file: %v", err)
		}
	}
	if err := File.Save(project, "hash", home, ProjectConfig{Apps: []string{"com.example.a"}}); err == nil {
		t.Fatal("a config that names no profile was saved")
	}
	// An approval is of one app, and goes with it when it is removed. What
	// an earlier isotty wrote for every app at once is read and not heeded.
	cfg.SetApproved("com.example.a", true)
	if err := File.Save(project, "hash", home, cfg); err != nil {
		t.Fatal(err)
	}
	if pinned, err := File.LoadPinned(project, "hash", home); err != nil || !pinned.Approves("com.example.a") || pinned.Approves("com.example.b") {
		t.Fatalf("pinned: %+v %v", pinned, err)
	}
	if gone := (ProjectConfig{Apps: slices.Clone(cfg.Apps), Approved: slices.Clone(cfg.Approved)}); !gone.Delete("com.example.a") || gone.Approves("com.example.a") {
		t.Fatalf("after the removal: %+v", gone)
	}
	old := "profile: default\napprove: true\napps:\n- com.example.a\n- com.example.b\n"
	for _, path := range []string{File.Path(project), File.PinPath(home, "hash")} {
		if err := os.WriteFile(path, []byte(old), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if pinned, err := File.LoadPinned(project, "hash", home); err != nil || len(pinned.Approved) != 0 {
		t.Fatalf("a file that approves every app: %+v %v", pinned, err)
	}
	// Removing the last app leaves no config.
	cfg.Delete("com.example.a")
	cfg.Delete("com.example.b")
	if err := File.Save(project, "hash", home, cfg); err != nil {
		t.Fatal(err)
	}
	if cfg, err := File.LoadPinned(project, "hash", home); err != nil || cfg != nil {
		t.Fatalf("after the last remove: %+v %v", cfg, err)
	}
	if err := ValidateBundle("com.example/../x"); err == nil {
		t.Fatal("a bundle id with a slash was taken")
	}
}
