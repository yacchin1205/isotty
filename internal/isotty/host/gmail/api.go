package gmail

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/yazawa/isotty/internal/isotty/host/googleuser"
)

// maxAnswer bounds what is read from Gmail for one answer; an attachment
// comes in one, base64-encoded, and Gmail takes at most 25 MB of them.
const maxAnswer = 48 << 20

// apiBase is the mailbox of the account whose token is sent.
var apiBase = "https://gmail.googleapis.com/gmail/v1/users/me"

// api is the host's view of the mailbox: every call carries the token.
type api struct {
	base   string
	tokens *googleuser.TokenSource
	client *http.Client
}

func newAPI(account googleuser.Account) *api {
	return &api{base: apiBase, tokens: googleuser.NewTokenSource(account), client: &http.Client{Timeout: 60 * time.Second, CheckRedirect: refuseRedirect}}
}

func refuseRedirect(*http.Request, []*http.Request) error {
	return errors.New("Gmail answered with a redirect, which the relay does not follow")
}

// get reads a JSON path under the mailbox, such as /labels, into out.
func (a *api) get(path string, params url.Values, out any) error {
	target := a.base + path
	if len(params) > 0 {
		target += "?" + params.Encode()
	}
	return a.call(http.MethodGet, target, nil, out)
}

// post sends a JSON body to a path under the mailbox and reads the answer
// into out.
func (a *api) post(path string, body any, out any) error {
	data, err := json.Marshal(body)
	if err != nil {
		return err
	}
	return a.call(http.MethodPost, a.base+path, data, out)
}

// call makes one call with the access token it holds. Gmail refuses a token
// the human revoked at once, long before it would expire; the relay then
// drops it and asks once for a new one, which tells whether the consent is
// gone.
func (a *api) call(method, target string, body []byte, out any) error {
	status, answer, err := a.do(method, target, body)
	if err != nil {
		return err
	}
	if status == http.StatusUnauthorized {
		a.tokens.Drop()
		if status, answer, err = a.do(method, target, body); err != nil {
			return err
		}
	}
	if status != http.StatusOK {
		return parseAPIError(status, answer)
	}
	return json.Unmarshal(answer, out)
}

func (a *api) do(method, target string, body []byte) (int, []byte, error) {
	token, err := a.tokens.Token()
	if err != nil {
		return 0, nil, err
	}
	req, err := http.NewRequest(method, target, bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := a.client.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("Gmail could not be reached: %w", withoutURL(err))
	}
	defer resp.Body.Close()
	answer, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer))
	if err != nil {
		return 0, nil, fmt.Errorf("read Gmail's answer: %w", err)
	}
	return resp.StatusCode, answer, nil
}

func parseAPIError(status int, body []byte) error {
	return googleuser.ParseAPIError("Gmail", status, body)
}

// withoutURL drops the URL from a transport error; it carries the query.
func withoutURL(err error) error {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return urlErr.Err
	}
	return err
}

// Profile is the address the token belongs to.
func (a *api) profile() (string, error) {
	var answer struct {
		EmailAddress string `json:"emailAddress"`
	}
	if err := a.get("/profile", nil, &answer); err != nil {
		return "", err
	}
	if answer.EmailAddress == "" {
		return "", errors.New("Gmail answered a profile without an address")
	}
	return answer.EmailAddress, nil
}

// Label is a Gmail label by its id and the name Gmail shows.
type Label struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func (a *api) labels() ([]Label, error) {
	var answer struct {
		Labels []Label `json:"labels"`
	}
	if err := a.get("/labels", nil, &answer); err != nil {
		return nil, err
	}
	return answer.Labels, nil
}

// resolveLabels finds the id of each named label, or says which do not
// exist.
func (a *api) resolveLabels(names []string) ([]Label, error) {
	all, err := a.labels()
	if err != nil {
		return nil, err
	}
	byName := map[string]Label{}
	for _, label := range all {
		byName[label.Name] = label
	}
	var found []Label
	var missing []string
	for _, name := range names {
		label, ok := byName[name]
		if !ok {
			missing = append(missing, name)
			continue
		}
		found = append(found, label)
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("the mailbox has no label %s; label names are as Gmail shows them, nested ones with their slashes", strings.Join(missing, ", "))
	}
	return found, nil
}

// Scopes are what the relay needs of the account: reading the mailbox,
// and drafts. Google has no scope narrower than the mailbox; the relay
// narrows it to the pinned labels.
var Scopes = []string{
	"https://www.googleapis.com/auth/gmail.readonly",
	"https://www.googleapis.com/auth/gmail.compose",
}

// PinnedAccount loads the account the project pins, once its consent
// covers Gmail. An account logged out, or never asked for Gmail, leaves
// Gmail unserved and nothing else.
func PinnedAccount(homeDir string, cfg ProjectConfig) (googleuser.Account, error) {
	account, err := googleuser.LoadAccount(homeDir, cfg.Account)
	if err != nil {
		return googleuser.Account{}, err
	}
	if !account.Has(Scopes) {
		return googleuser.Account{}, fmt.Errorf("the consent of %s does not cover Gmail; run `isotty host gmail add --account %s` to consent", account.Address, account.Address)
	}
	return account, nil
}

// Check makes sure Gmail answers the account and has each named label. The
// consent passes without the Gmail API enabled in the client's project, but
// every read then fails; the error names the page that enables it.
func Check(account googleuser.Account, labels []string) error {
	a := newAPI(account)
	address, err := a.profile()
	if err != nil {
		return err
	}
	if !strings.EqualFold(address, account.Address) {
		return fmt.Errorf("Gmail answered for %s, not %s", address, account.Address)
	}
	_, err = a.resolveLabels(labels)
	return err
}
