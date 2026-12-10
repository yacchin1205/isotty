package googleuser

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// identityScopes are what login asks for: who the account is, nothing of
// its data. The services ask for their own scopes on top.
var identityScopes = []string{"openid", "email"}

// consentTimeout bounds how long a consent waits for the human.
const consentTimeout = 10 * time.Minute

// Client is the OAuth client the human made for themselves: a desktop app,
// which answers on any port of the loopback.
type Client struct {
	ID       string
	Secret   string
	AuthURI  string
	TokenURI string
}

func (a Account) client() Client {
	return Client{ID: a.ClientID, Secret: a.ClientSecret, AuthURI: a.AuthURI, TokenURI: a.TokenURI}
}

// ReadClient reads the client JSON Google Cloud Console downloads. It must
// not be inside the project, which is synced into the VM.
func ReadClient(projectPath, path string) (Client, error) {
	absPath, err := filepath.Abs(path)
	if err != nil {
		return Client{}, fmt.Errorf("resolve %s: %w", path, err)
	}
	if rel, err := filepath.Rel(projectPath, absPath); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return Client{}, fmt.Errorf("%s is inside the project, which is synced into the VM; move the client JSON out of the project first", path)
	}
	data, err := os.ReadFile(absPath)
	if err != nil {
		return Client{}, fmt.Errorf("read %s: %w", path, err)
	}
	var file map[string]struct {
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret"`
		AuthURI      string `json:"auth_uri"`
		TokenURI     string `json:"token_uri"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		return Client{}, fmt.Errorf("%s is not a client JSON: %w", path, err)
	}
	installed, ok := file["installed"]
	if !ok {
		return Client{}, fmt.Errorf("%s is not a desktop app client; create an OAuth client of type \"Desktop app\" and download its JSON", path)
	}
	for key, value := range map[string]string{"client_id": installed.ClientID, "auth_uri": installed.AuthURI, "token_uri": installed.TokenURI} {
		if value == "" {
			return Client{}, fmt.Errorf("%s does not define %s", path, key)
		}
	}
	return Client{ID: installed.ClientID, Secret: installed.ClientSecret, AuthURI: installed.AuthURI, TokenURI: installed.TokenURI}, nil
}

// Request is one consent to ask for.
type Request struct {
	Scopes []string
	// LoginHint names the account when the consent adds scopes to it.
	LoginHint string
}

// Grant is what a consent gave.
type Grant struct {
	Address      string
	RefreshToken string
	Scopes       []string
}

// Consenter asks the human for a consent; Consent is the real one, and
// tests answer in its place.
type Consenter func(Client, Request) (Grant, error)

// Consent asks the human, in their browser, for the scopes of the request
// on top of the account's identity and of what was granted before, and
// returns what Google gave. The answer comes back to a port of the
// loopback; PKCE and the state tie it to this request.
func Consent(ctx context.Context, open func(string) error, stdout io.Writer) Consenter {
	return func(client Client, request Request) (Grant, error) {
		return consent(ctx, client, request, open, stdout)
	}
}

func consent(ctx context.Context, client Client, request Request, open func(string) error, stdout io.Writer) (Grant, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return Grant{}, fmt.Errorf("listen on the loopback for the consent: %w", err)
	}
	defer listener.Close()
	redirect := "http://" + listener.Addr().String()
	verifier := randomString(64)
	challenge := sha256.Sum256([]byte(verifier))
	state := randomString(16)
	scopes := append(slices.Clone(identityScopes), request.Scopes...)
	params := url.Values{
		"client_id":              {client.ID},
		"redirect_uri":           {redirect},
		"response_type":          {"code"},
		"scope":                  {strings.Join(scopes, " ")},
		"access_type":            {"offline"},
		"prompt":                 {"consent"},
		"include_granted_scopes": {"true"},
		"code_challenge":         {base64.RawURLEncoding.EncodeToString(challenge[:])},
		"code_challenge_method":  {"S256"},
		"state":                  {state},
	}
	if request.LoginHint != "" {
		params.Set("login_hint", request.LoginHint)
	}
	consentURL := client.AuthURI + "?" + params.Encode()

	answers := make(chan url.Values, 1)
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path != "/" {
			http.NotFound(w, req)
			return
		}
		select {
		case answers <- req.URL.Query():
		default:
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprintln(w, "isotty: the answer reached the terminal. You can close this tab.")
	})}
	go server.Serve(listener)
	defer server.Close()

	fmt.Fprintf(stdout, "Opening the consent page in your browser. If it does not open, visit:\n%s\n", consentURL)
	if err := open(consentURL); err != nil {
		fmt.Fprintf(stdout, "Could not open the browser (%s); open the URL above yourself.\n", err)
	}
	ctx, cancel := context.WithTimeout(ctx, consentTimeout)
	defer cancel()
	var answer url.Values
	select {
	case answer = <-answers:
	case <-ctx.Done():
		return Grant{}, fmt.Errorf("no answer from the consent page within %s", consentTimeout)
	}
	if e := answer.Get("error"); e != "" {
		return Grant{}, fmt.Errorf("the consent was not given: %s", e)
	}
	if answer.Get("state") != state {
		return Grant{}, errors.New("the answer on the loopback does not belong to this consent")
	}
	var tokens struct {
		RefreshToken string `json:"refresh_token"`
		Scope        string `json:"scope"`
		IDToken      string `json:"id_token"`
	}
	if err := postForm(http.DefaultClient, client.TokenURI, url.Values{
		"code":          {answer.Get("code")},
		"client_id":     {client.ID},
		"client_secret": {client.Secret},
		"redirect_uri":  {redirect},
		"grant_type":    {"authorization_code"},
		"code_verifier": {verifier},
	}, &tokens); err != nil {
		return Grant{}, err
	}
	granted := strings.Fields(tokens.Scope)
	for _, scope := range request.Scopes {
		if !slices.Contains(granted, scope) {
			return Grant{}, fmt.Errorf("the consent did not grant %s; consent again and leave every box checked", scope)
		}
	}
	if tokens.RefreshToken == "" {
		return Grant{}, errors.New("Google gave no refresh token")
	}
	address, err := idTokenEmail(tokens.IDToken)
	if err != nil {
		return Grant{}, err
	}
	return Grant{Address: address, RefreshToken: tokens.RefreshToken, Scopes: granted}, nil
}

// idTokenEmail reads the verified address from the ID token. The token
// came straight from Google's token endpoint over TLS, so its signature is
// not checked again.
func idTokenEmail(idToken string) (string, error) {
	parts := strings.Split(idToken, ".")
	if len(parts) != 3 {
		return "", errors.New("Google gave no ID token, so the account is unknown")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", fmt.Errorf("read the ID token: %w", err)
	}
	var claims struct {
		Email         string `json:"email"`
		EmailVerified bool   `json:"email_verified"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil {
		return "", fmt.Errorf("read the ID token: %w", err)
	}
	if claims.Email == "" || !claims.EmailVerified {
		return "", errors.New("the ID token carries no verified address")
	}
	return claims.Email, nil
}

func randomString(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)[:n]
}

// Login asks for the account's identity alone and returns the account to
// keep. A login again as the same account keeps the scopes granted before.
func Login(client Client, consent Consenter) (Account, error) {
	grant, err := consent(client, Request{})
	if err != nil {
		return Account{}, err
	}
	return Account{Address: grant.Address, ClientID: client.ID, ClientSecret: client.Secret, AuthURI: client.AuthURI, TokenURI: client.TokenURI, RefreshToken: grant.RefreshToken, Scopes: grant.Scopes}, nil
}

// Extend asks the account's owner for more scopes, on top of those granted
// before, and returns the account with the new token. The consent must come
// from the same account.
func Extend(account Account, scopes []string, consent Consenter) (Account, error) {
	grant, err := consent(account.client(), Request{Scopes: scopes, LoginHint: account.Address})
	if err != nil {
		return Account{}, err
	}
	if !strings.EqualFold(grant.Address, account.Address) {
		return Account{}, fmt.Errorf("the consent came from %s, not %s; consent as %s", grant.Address, account.Address, account.Address)
	}
	account.RefreshToken = grant.RefreshToken
	account.Scopes = grant.Scopes
	return account, nil
}

// tokenError is how Google's token endpoint refuses.
type tokenError struct {
	Error       string `json:"error"`
	Description string `json:"error_description"`
}

func postForm(client *http.Client, endpoint string, form url.Values, out any) error {
	resp, err := client.PostForm(endpoint, form)
	if err != nil {
		return fmt.Errorf("reach %s: %w", endpoint, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("read the answer of %s: %w", endpoint, err)
	}
	if resp.StatusCode != http.StatusOK {
		var refused tokenError
		if json.Unmarshal(body, &refused) == nil && refused.Error != "" {
			if refused.Error == "invalid_grant" {
				return fmt.Errorf("Google refused the refresh token (%s: %s): the consent was revoked or has expired; run `isotty host google-user login` again", refused.Error, refused.Description)
			}
			return fmt.Errorf("%s answered %d: %s: %s", endpoint, resp.StatusCode, refused.Error, refused.Description)
		}
		return fmt.Errorf("%s answered %d", endpoint, resp.StatusCode)
	}
	return json.Unmarshal(body, out)
}

// TokenSource keeps an access token of the account, refreshed with its
// refresh token shortly before it expires.
type TokenSource struct {
	account Account
	client  *http.Client
	now     func() time.Time

	mu      sync.Mutex
	token   string
	expires time.Time
}

const tokenReuseMargin = 5 * time.Minute

func NewTokenSource(account Account) *TokenSource {
	return &TokenSource{account: account, client: &http.Client{Timeout: 30 * time.Second}, now: time.Now}
}

func (s *TokenSource) Token() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.token != "" && s.now().Add(tokenReuseMargin).Before(s.expires) {
		return s.token, nil
	}
	var answer struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := postForm(s.client, s.account.TokenURI, url.Values{
		"refresh_token": {s.account.RefreshToken},
		"client_id":     {s.account.ClientID},
		"client_secret": {s.account.ClientSecret},
		"grant_type":    {"refresh_token"},
	}, &answer); err != nil {
		return "", err
	}
	if answer.AccessToken == "" {
		return "", errors.New("Google gave no access token for the refresh token")
	}
	s.token = answer.AccessToken
	s.expires = s.now().Add(time.Duration(answer.ExpiresIn) * time.Second)
	return s.token, nil
}

// Drop forgets the access token, so that the next Token asks for a new
// one: an API refused it, as it does one whose consent was revoked.
func (s *TokenSource) Drop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.token = ""
}

// RevokeEndpoint ends a consent at Google.
var RevokeEndpoint = "https://oauth2.googleapis.com/revoke"

// Revoke ends the account's consent at Google, for every scope. A refresh
// token Google no longer knows has nothing left to revoke.
func Revoke(account Account) error {
	resp, err := http.PostForm(RevokeEndpoint, url.Values{"token": {account.RefreshToken}})
	if err != nil {
		return fmt.Errorf("reach %s: %w", RevokeEndpoint, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		return nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("read the answer of %s: %w", RevokeEndpoint, err)
	}
	var refused tokenError
	if json.Unmarshal(body, &refused) == nil && refused.Error == "invalid_token" {
		return nil
	}
	return fmt.Errorf("%s answered %d: %s", RevokeEndpoint, resp.StatusCode, strings.TrimSpace(string(body)))
}

// APIError is a Google API refusing a call. ActivationURL is where the API
// is turned on in the client's project, when that is why.
type APIError struct {
	API           string
	Status        int
	Message       string
	ActivationURL string
}

func (e *APIError) Error() string {
	if e.ActivationURL != "" {
		return fmt.Sprintf("the %s API is not enabled in the OAuth client's Google Cloud project; enable it at %s, wait a few minutes, and try again", e.API, e.ActivationURL)
	}
	return fmt.Sprintf("%s answered %d: %s", e.API, e.Status, e.Message)
}

// ParseAPIError reads the error a Google API answered with.
func ParseAPIError(api string, status int, body []byte) error {
	var answer struct {
		Error struct {
			Message string `json:"message"`
			Details []struct {
				Reason   string            `json:"reason"`
				Metadata map[string]string `json:"metadata"`
			} `json:"details"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &answer); err != nil || answer.Error.Message == "" {
		return &APIError{API: api, Status: status, Message: strings.TrimSpace(string(body))}
	}
	e := &APIError{API: api, Status: status, Message: answer.Error.Message}
	for _, detail := range answer.Error.Details {
		if detail.Reason == "SERVICE_DISABLED" {
			e.ActivationURL = detail.Metadata["activationUrl"]
		}
	}
	return e
}
