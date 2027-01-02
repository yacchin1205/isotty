package dok

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

// Storage is the bucket a task's input waits in: Sakura's object storage,
// which speaks S3. Only what the relay needs of S3 is here: put a file,
// make a URL that gets it until it expires, delete it.
type Storage struct {
	// Base is the site's address, https://s3.isk01.sakurastorage.jp say.
	Base            string
	Region          string
	Bucket          string
	AccessKeyID     string
	SecretAccessKey string
	HTTP            *http.Client
	// Now is the clock the signatures carry. Tests set it.
	Now func() time.Time
}

func NewStorage(cfg HostConfig) *Storage {
	return &Storage{
		Base: "https://" + cfg.Endpoint, Region: cfg.Region, Bucket: cfg.Bucket,
		AccessKeyID: cfg.AccessKeyID, SecretAccessKey: cfg.SecretAccessKey,
		HTTP: &http.Client{Timeout: 5 * time.Minute}, Now: time.Now,
	}
}

const amzTime = "20060102T150405Z"

// path addresses the object with the bucket in the path, as Sakura's
// object storage takes it.
func (s *Storage) path(key string) string {
	return (&url.URL{Path: "/" + s.Bucket + "/" + key}).EscapedPath()
}

func (s *Storage) host() string {
	return strings.TrimPrefix(strings.TrimPrefix(s.Base, "https://"), "http://")
}

// sign is Signature Version 4 of a canonical request for S3.
func (s *Storage) sign(when, canonical string) (scope, signature string) {
	scope = when[:8] + "/" + s.Region + "/s3/aws4_request"
	hashed := sha256.Sum256([]byte(canonical))
	toSign := strings.Join([]string{"AWS4-HMAC-SHA256", when, scope, hex.EncodeToString(hashed[:])}, "\n")
	key := []byte("AWS4" + s.SecretAccessKey)
	for _, part := range []string{when[:8], s.Region, "s3", "aws4_request"} {
		key = hmacSHA256(key, part)
	}
	return scope, hex.EncodeToString(hmacSHA256(key, toSign))
}

func hmacSHA256(key []byte, data string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(data))
	return mac.Sum(nil)
}

// do sends a request signed in its headers and returns the answer's body
// when the status is the one wanted.
func (s *Storage) do(method, key string, body []byte, want int) error {
	when := s.Now().UTC().Format(amzTime)
	hashed := sha256.Sum256(body)
	digest := hex.EncodeToString(hashed[:])
	headers := map[string]string{"host": s.host(), "x-amz-content-sha256": digest, "x-amz-date": when}
	names := make([]string, 0, len(headers))
	for name := range headers {
		names = append(names, name)
	}
	sort.Strings(names)
	canonical := method + "\n" + s.path(key) + "\n\n"
	for _, name := range names {
		canonical += name + ":" + headers[name] + "\n"
	}
	signed := strings.Join(names, ";")
	canonical += "\n" + signed + "\n" + digest
	scope, signature := s.sign(when, canonical)

	req, err := http.NewRequest(method, s.Base+s.path(key), bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("x-amz-content-sha256", digest)
	req.Header.Set("x-amz-date", when)
	req.Header.Set("Authorization", fmt.Sprintf("AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s", s.AccessKeyID, scope, signed, signature))
	resp, err := s.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("object storage: %w", err)
	}
	defer resp.Body.Close()
	answer, err := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	if err != nil {
		return fmt.Errorf("object storage: %w", err)
	}
	if resp.StatusCode != want {
		return fmt.Errorf("object storage: %s %s: %s %s", method, key, resp.Status, strings.TrimSpace(string(answer)))
	}
	return nil
}

// Put stores data under key.
func (s *Storage) Put(key string, data []byte) error {
	return s.do(http.MethodPut, key, data, http.StatusOK)
}

// Delete removes what is under key; S3 answers the same for a key that
// holds nothing.
func (s *Storage) Delete(key string) error {
	return s.do(http.MethodDelete, key, nil, http.StatusNoContent)
}

// GetURL is a URL that gets what is under key, without credentials, for
// as long as expires.
func (s *Storage) GetURL(key string, expires time.Duration) string {
	when := s.Now().UTC().Format(amzTime)
	scope := when[:8] + "/" + s.Region + "/s3/aws4_request"
	query := url.Values{
		"X-Amz-Algorithm":     {"AWS4-HMAC-SHA256"},
		"X-Amz-Credential":    {s.AccessKeyID + "/" + scope},
		"X-Amz-Date":          {when},
		"X-Amz-Expires":       {fmt.Sprint(int(expires.Seconds()))},
		"X-Amz-SignedHeaders": {"host"},
	}
	// S3 wants a space as %20, which Encode writes as +; none of these
	// values holds one.
	encoded := query.Encode()
	canonical := strings.Join([]string{http.MethodGet, s.path(key), encoded, "host:" + s.host(), "", "host", "UNSIGNED-PAYLOAD"}, "\n")
	_, signature := s.sign(when, canonical)
	return s.Base + s.path(key) + "?" + encoded + "&X-Amz-Signature=" + signature
}
