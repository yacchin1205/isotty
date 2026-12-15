package appstore

import (
	"context"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Upstream is App Store Connect's API.
const Upstream = "https://api.appstoreconnect.apple.com"

// tokenLife is how long a token is good for. App Store Connect takes none
// that lives longer than twenty minutes; one request needs far less.
const tokenLife = 5 * time.Minute

// maxPages bounds how many pages of one list are read.
const maxPages = 20

// API reads App Store Connect with the host's key.
type API struct {
	key    Key
	base   string
	client *http.Client
	now    func() time.Time
}

func NewAPI(key Key) *API {
	return &API{key: key, base: Upstream, client: &http.Client{Timeout: 60 * time.Second}, now: time.Now}
}

// param is one query parameter of a request. They are kept in order, as
// written, so that the token's scope names the request as it is sent.
type param struct{ name, value string }

// APIError is App Store Connect's refusal of a request.
type APIError struct {
	Status int
	Detail string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("App Store Connect answered %d: %s", e.Status, e.Detail)
}

// resource is one object of a JSON:API document.
type resource struct {
	Type          string                  `json:"type"`
	ID            string                  `json:"id"`
	Attributes    json.RawMessage         `json:"attributes"`
	Relationships map[string]relationship `json:"relationships"`
}

type relationship struct {
	Data json.RawMessage `json:"data"`
}

// ids returns the ids the relationship names: one, several or none.
func (r relationship) ids() []string {
	var one struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(r.Data, &one) == nil && one.ID != "" {
		return []string{one.ID}
	}
	var many []struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(r.Data, &many) != nil {
		return nil
	}
	ids := make([]string, len(many))
	for i, m := range many {
		ids[i] = m.ID
	}
	return ids
}

type document struct {
	Data     json.RawMessage `json:"data"`
	Included []resource      `json:"included"`
	Links    struct {
		Next string `json:"next"`
	} `json:"links"`
}

// token signs a token for the one request: its scope names it, so that
// the token reads that and nothing else, whatever the key's role allows.
// App Store Connect leaves limit, cursor and sort out of the comparison.
func (a *API) token(path string, params []param) (string, error) {
	scope := "GET " + path
	var query []string
	for _, p := range params {
		if p.name != "limit" && p.name != "cursor" && p.name != "sort" {
			query = append(query, p.name+"="+p.value)
		}
	}
	if len(query) > 0 {
		scope += "?" + strings.Join(query, "&")
	}
	now := a.now()
	// An individual key's token names no issuer: it stands for its user.
	claims := map[string]any{
		"sub":   "user",
		"iat":   now.Unix(),
		"exp":   now.Add(tokenLife).Unix(),
		"aud":   "appstoreconnect-v1",
		"scope": []string{scope},
	}
	header, err := json.Marshal(map[string]string{"alg": "ES256", "kid": a.key.ID, "typ": "JWT"})
	if err != nil {
		return "", err
	}
	payload, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	encode := base64.RawURLEncoding.EncodeToString
	signed := encode(header) + "." + encode(payload)
	digest := sha256.Sum256([]byte(signed))
	r, s, err := ecdsa.Sign(rand.Reader, a.key.Private, digest[:])
	if err != nil {
		return "", fmt.Errorf("sign the App Store Connect token: %w", err)
	}
	// ES256 is the two numbers side by side, 32 bytes each.
	signature := make([]byte, 64)
	r.FillBytes(signature[:32])
	s.FillBytes(signature[32:])
	return signed + "." + encode(signature), nil
}

// fetch reads one page.
func (a *API) fetch(ctx context.Context, token, address string) (document, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return document{}, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := a.client.Do(req)
	if err != nil {
		return document{}, fmt.Errorf("reach App Store Connect: %w", err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 20<<20))
	if err != nil {
		return document{}, fmt.Errorf("read App Store Connect's answer: %w", err)
	}
	if res.StatusCode != http.StatusOK {
		return document{}, &APIError{Status: res.StatusCode, Detail: errorDetail(body)}
	}
	var doc document
	if err := json.Unmarshal(body, &doc); err != nil {
		return document{}, fmt.Errorf("parse App Store Connect's answer: %w", err)
	}
	return doc, nil
}

func errorDetail(body []byte) string {
	var answer struct {
		Errors []struct {
			Code   string `json:"code"`
			Title  string `json:"title"`
			Detail string `json:"detail"`
		} `json:"errors"`
	}
	if json.Unmarshal(body, &answer) != nil || len(answer.Errors) == 0 {
		return strings.TrimSpace(string(body))
	}
	parts := make([]string, len(answer.Errors))
	for i, e := range answer.Errors {
		parts[i] = strings.TrimSpace(e.Code + " " + e.Title + ": " + e.Detail)
	}
	return strings.Join(parts, "; ")
}

func (a *API) address(path string, params []param) string {
	query := url.Values{}
	for _, p := range params {
		query.Set(p.name, p.value)
	}
	address := a.base + path
	if len(query) > 0 {
		address += "?" + query.Encode()
	}
	return address
}

// list reads every page of a list, and what the pages include.
func (a *API) list(ctx context.Context, path string, params ...param) ([]resource, []resource, error) {
	return a.pages(ctx, maxPages, true, path, params)
}

// page reads the first page of a list.
func (a *API) page(ctx context.Context, path string, params ...param) ([]resource, []resource, error) {
	return a.pages(ctx, 1, false, path, params)
}

// pages reads up to limit pages of a list; all says that more pages than
// that are an error and not what is left unread.
func (a *API) pages(ctx context.Context, limit int, all bool, path string, params []param) ([]resource, []resource, error) {
	token, err := a.token(path, params)
	if err != nil {
		return nil, nil, err
	}
	var data, included []resource
	address := a.address(path, params)
	for page := 0; address != ""; page++ {
		if page == limit {
			if !all {
				break
			}
			return nil, nil, fmt.Errorf("App Store Connect's answer to %s has more than %d pages", path, maxPages)
		}
		// The next page is where App Store Connect says, which is the
		// same request with a cursor; the token goes nowhere else.
		if !strings.HasPrefix(address, a.base+path) {
			return nil, nil, fmt.Errorf("App Store Connect names %s as the next page of %s", address, path)
		}
		doc, err := a.fetch(ctx, token, address)
		if err != nil {
			return nil, nil, err
		}
		var items []resource
		if err := json.Unmarshal(doc.Data, &items); err != nil {
			return nil, nil, fmt.Errorf("parse App Store Connect's answer to %s: %w", path, err)
		}
		data, included = append(data, items...), append(included, doc.Included...)
		address = doc.Links.Next
	}
	return data, included, nil
}

// one reads a single object, and what the answer includes; the object is
// nil when App Store Connect has none there, which it tells with an empty
// answer or with 404.
func (a *API) one(ctx context.Context, path string, params ...param) (*resource, []resource, error) {
	token, err := a.token(path, params)
	if err != nil {
		return nil, nil, err
	}
	doc, err := a.fetch(ctx, token, a.address(path, params))
	if apiErr, ok := err.(*APIError); ok && apiErr.Status == http.StatusNotFound {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	if len(doc.Data) == 0 || string(doc.Data) == "null" {
		return nil, nil, nil
	}
	var item resource
	if err := json.Unmarshal(doc.Data, &item); err != nil {
		return nil, nil, fmt.Errorf("parse App Store Connect's answer to %s: %w", path, err)
	}
	return &item, doc.Included, nil
}
