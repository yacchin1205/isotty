// Package login tells when the human last logged in to what a wake needs
// on the host, so that a login expected to end before a wake is told of
// while logging in again still helps.
package login

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/yazawa/isotty/internal/isotty/host/aws"
)

// Login is one of the human's logins on the host, as it stands now.
type Login struct {
	// Name tells the human which, and Again what logs in anew.
	Name, Again string
	// Started is when the human logged in; zero when they are logged out.
	Started time.Time
	// Lasts is how long a login is expected to last: the human's setting,
	// since neither gcloud nor AWS tells when one ends.
	Lasts time.Duration
}

// Ends is when the login is expected to end.
func (l Login) Ends() time.Time {
	return l.Started.Add(l.Lasts)
}

// Ahead is how long before a wake a login that is short for it is told
// of: near enough to the wake that the human need not log in a day early.
const Ahead = 12 * time.Hour

// Short is true from Ahead before the wake at at, while this login is
// expected to end before it. Where a login lasts less than Ahead it is
// true only from the moment a new one would last until the wake: earlier,
// logging in again would not help. A wake whose time has come is tried as
// it is.
func (l Login) Short(at, now time.Time) bool {
	return at.After(now) && l.Ends().Before(at) && !now.Before(at.Add(-min(l.Lasts, Ahead)))
}

// Gcloud is the login of the gcloud CLI, which every wake needs to start
// the VM. The file of its credentials is written when the human logs in,
// and not when an access token is renewed.
func Gcloud(lasts time.Duration) (Login, error) {
	dir := os.Getenv("CLOUDSDK_CONFIG")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return Login{}, err
		}
		dir = filepath.Join(home, ".config", "gcloud")
	}
	login := Login{Name: "gcloud", Again: "gcloud auth login", Lasts: lasts}
	info, err := os.Stat(filepath.Join(dir, "credentials.db"))
	if errors.Is(err, os.ErrNotExist) {
		return login, nil
	}
	if err != nil {
		return Login{}, err
	}
	login.Started = info.ModTime()
	return login, nil
}

// AWS is the login of `aws login` under the profile, the aws CLI's default
// when none is named. ok is false for a profile that logs in another way,
// of which nothing here tells when it began.
func AWS(profile string, lasts time.Duration) (login Login, ok bool, err error) {
	session, err := aws.CLI(profile, "configure", "get", "login_session")
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 && len(exit.Stderr) == 0 {
		// How `aws configure get` tells of a setting the profile has not.
		return Login{}, false, nil
	}
	if err != nil {
		return Login{}, false, err
	}
	dir := os.Getenv("AWS_LOGIN_CACHE_DIRECTORY")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return Login{}, false, err
		}
		dir = filepath.Join(home, ".aws", "login", "cache")
	}
	again := "aws login"
	name := "AWS"
	if profile != "" {
		again += " --profile " + profile
		name += " (profile " + profile + ")"
	}
	login = Login{Name: name, Again: again, Lasts: lasts}
	// The cache of a login session is named by the hash of its name.
	sum := sha256.Sum256([]byte(strings.TrimSpace(string(session))))
	path := filepath.Join(dir, hex.EncodeToString(sum[:])+".json")
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return login, true, nil
	}
	if err != nil {
		return Login{}, false, err
	}
	login.Started, err = issuedAt(data)
	if err != nil {
		return Login{}, false, fmt.Errorf("%s: %w", path, err)
	}
	return login, true, nil
}

// issuedAt is when the identity token of an `aws login` cache was issued:
// the credentials beside it are renewed every fifteen minutes, the token
// only by a login.
func issuedAt(cache []byte) (time.Time, error) {
	var cached struct {
		IDToken string `json:"idToken"`
	}
	if err := json.Unmarshal(cache, &cached); err != nil {
		return time.Time{}, err
	}
	parts := strings.Split(cached.IDToken, ".")
	if len(parts) != 3 {
		return time.Time{}, errors.New("no identity token that tells when the login began")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return time.Time{}, fmt.Errorf("identity token: %w", err)
	}
	var claims struct {
		IssuedAt int64 `json:"iat"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil {
		return time.Time{}, fmt.Errorf("identity token: %w", err)
	}
	if claims.IssuedAt == 0 {
		return time.Time{}, errors.New("the identity token does not tell when it was issued")
	}
	return time.Unix(claims.IssuedAt, 0), nil
}

// Told is a login's being short for a wake that the human was told of.
type Told struct {
	Login   string    `json:"login"`
	Started time.Time `json:"started"`
	Wake    string    `json:"wake"`
	At      time.Time `json:"at"`
}

func toldPath(homeDir string) string {
	return filepath.Join(homeDir, "login-told.json")
}

// LoadTold returns what the human was told of, without the wakes whose
// time has passed.
func LoadTold(homeDir string, now time.Time) ([]Told, error) {
	data, err := os.ReadFile(toldPath(homeDir))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var all, told []Told
	if err := json.Unmarshal(data, &all); err != nil {
		return nil, fmt.Errorf("parse %s: %w", toldPath(homeDir), err)
	}
	for _, t := range all {
		if t.At.After(now) {
			told = append(told, t)
		}
	}
	return told, nil
}

func SaveTold(homeDir string, told []Told) error {
	data, err := json.MarshalIndent(told, "", "  ")
	if err != nil {
		return err
	}
	tmp := toldPath(homeDir) + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, toldPath(homeDir))
}
