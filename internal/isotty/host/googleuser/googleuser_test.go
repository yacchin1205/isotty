package googleuser

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const me = "me@example.com"

const readonly = "https://www.googleapis.com/auth/gmail.readonly"

func TestAccount(t *testing.T) {
	home := t.TempDir()
	account := Account{Address: me, ClientID: "id", AuthURI: "https://a", TokenURI: "https://t", RefreshToken: "r", Scopes: []string{readonly, "openid"}}
	if err := SaveAccount(home, account); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(AccountPath(home, me))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("account file = %v, %v", info, err)
	}
	got, err := LoadAccount(home, me)
	if err != nil || got.RefreshToken != "r" || !got.Has([]string{readonly}) || got.Has([]string{"email"}) {
		t.Fatalf("LoadAccount = %+v, %v", got, err)
	}
	if _, err := LoadAccount(home, "other@example.com"); err == nil || !strings.Contains(err.Error(), "isotty host google-user login") {
		t.Fatalf("missing account = %v", err)
	}
	if _, err := LoadAccount(home, "../x@y"); err == nil {
		t.Fatal("a path for an address passed")
	}
	accounts, err := Accounts(home)
	if err != nil || len(accounts) != 1 || accounts[0].Address != me {
		t.Fatalf("Accounts = %v, %v", accounts, err)
	}
	if accounts, err := Accounts(t.TempDir()); err != nil || accounts != nil {
		t.Fatalf("no accounts = %v, %v", accounts, err)
	}
}

func TestReadClient(t *testing.T) {
	project, outside := t.TempDir(), t.TempDir()
	desktop := `{"installed":{"client_id":"id","client_secret":"s","auth_uri":"https://a","token_uri":"https://t"}}`
	write := func(dir, name, content string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	if c, err := ReadClient(project, write(outside, "client.json", desktop)); err != nil || c.ID != "id" || c.Secret != "s" {
		t.Fatalf("ReadClient = %v, %v", c, err)
	}
	if _, err := ReadClient(project, write(project, "client.json", desktop)); err == nil || !strings.Contains(err.Error(), "inside the project") {
		t.Fatalf("inside the project = %v", err)
	}
	if _, err := ReadClient(project, write(outside, "web.json", `{"web":{"client_id":"id"}}`)); err == nil || !strings.Contains(err.Error(), "Desktop app") {
		t.Fatalf("web client = %v", err)
	}
}

func idToken(t *testing.T, email string, verified bool) string {
	payload, err := json.Marshal(map[string]any{"email": email, "email_verified": verified})
	if err != nil {
		t.Fatal(err)
	}
	return "e30." + base64.RawURLEncoding.EncodeToString(payload) + ".sig"
}

// fakeConsent is Google's token endpoint, and a browser that answers the
// consent page at once.
type fakeConsent struct {
	t         *testing.T
	token     *httptest.Server
	asked     url.Values
	exchanged url.Values
	scope     string
	email     string
	verified  bool
	answer    url.Values
}

func newFakeConsent(t *testing.T) *fakeConsent {
	f := &fakeConsent{t: t, scope: "openid https://www.googleapis.com/auth/userinfo.email", email: me, verified: true}
	f.token = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		req.ParseForm()
		f.exchanged = req.Form
		fmt.Fprintf(w, `{"refresh_token":"r","scope":%q,"id_token":%q}`, f.scope, idToken(t, f.email, f.verified))
	}))
	t.Cleanup(f.token.Close)
	return f
}

func (f *fakeConsent) client() Client {
	return Client{ID: "id", Secret: "s", AuthURI: "https://accounts.example/auth", TokenURI: f.token.URL}
}

func (f *fakeConsent) consenter() Consenter {
	return Consent(context.Background(), func(consentURL string) error {
		parsed, err := url.Parse(consentURL)
		if err != nil {
			return err
		}
		f.asked = parsed.Query()
		back := url.Values{"code": {"c"}, "state": {f.asked.Get("state")}}
		for k, v := range f.answer {
			back[k] = v
		}
		go http.Get(f.asked.Get("redirect_uri") + "/?" + back.Encode())
		return nil
	}, io.Discard)
}

func TestLoginAsksForTheIdentityAlone(t *testing.T) {
	f := newFakeConsent(t)
	account, err := Login(f.client(), f.consenter())
	if err != nil || account.Address != me || account.RefreshToken != "r" || account.TokenURI != f.token.URL {
		t.Fatalf("Login = %+v, %v", account, err)
	}
	if f.asked.Get("scope") != "openid email" || f.asked.Get("include_granted_scopes") != "true" || f.asked.Get("access_type") != "offline" || f.asked.Get("code_challenge_method") != "S256" {
		t.Fatalf("asked %v", f.asked)
	}
	if f.exchanged.Get("code") != "c" || f.exchanged.Get("code_verifier") == "" || f.exchanged.Get("grant_type") != "authorization_code" {
		t.Fatalf("exchanged %v", f.exchanged)
	}
	f.verified = false
	if _, err := Login(f.client(), f.consenter()); err == nil || !strings.Contains(err.Error(), "no verified address") {
		t.Fatalf("unverified = %v", err)
	}
}

func TestConsentRefusals(t *testing.T) {
	f := newFakeConsent(t)
	f.answer = url.Values{"state": {"forged"}}
	if _, err := Login(f.client(), f.consenter()); err == nil || !strings.Contains(err.Error(), "does not belong") {
		t.Fatalf("forged state = %v", err)
	}
	f.answer = url.Values{"error": {"access_denied"}}
	if _, err := Login(f.client(), f.consenter()); err == nil || !strings.Contains(err.Error(), "access_denied") {
		t.Fatalf("refused = %v", err)
	}
}

func TestExtendAddsScopes(t *testing.T) {
	f := newFakeConsent(t)
	account, err := Login(f.client(), f.consenter())
	if err != nil {
		t.Fatal(err)
	}
	f.scope = "openid " + readonly
	account, err = Extend(account, []string{readonly}, f.consenter())
	if err != nil || !account.Has([]string{readonly}) {
		t.Fatalf("Extend = %+v, %v", account, err)
	}
	if f.asked.Get("login_hint") != me || !slices.Contains(strings.Fields(f.asked.Get("scope")), readonly) {
		t.Fatalf("asked %v", f.asked)
	}
	f.scope = "openid"
	if _, err := Extend(account, []string{readonly}, f.consenter()); err == nil || !strings.Contains(err.Error(), "did not grant "+readonly) {
		t.Fatalf("partial grant = %v", err)
	}
	f.scope = "openid " + readonly
	f.email = "someone@example.com"
	if _, err := Extend(account, []string{readonly}, f.consenter()); err == nil || !strings.Contains(err.Error(), "came from someone@example.com") {
		t.Fatalf("another account = %v", err)
	}
}

func TestParseAPIError(t *testing.T) {
	err := ParseAPIError("Gmail", 403, []byte(`{"error":{"message":"m","details":[{"reason":"SERVICE_DISABLED","metadata":{"activationUrl":"https://enable"}}]}}`))
	if !strings.Contains(err.Error(), "the Gmail API is not enabled") || !strings.Contains(err.Error(), "https://enable") {
		t.Fatalf("disabled = %v", err)
	}
	if err := ParseAPIError("Gmail", 500, []byte("oops")); err.Error() != "Gmail answered 500: oops" {
		t.Fatalf("plain = %v", err)
	}
}
