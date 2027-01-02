package isotty

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yazawa/isotty/internal/isotty/host/aws"
	"github.com/yazawa/isotty/internal/isotty/host/wake"
)

// loginHost is a host with a gcloud login, an `aws login` under the
// profile work, and a project that takes wakes and acts on AWS.
type loginHost struct {
	t                   *testing.T
	home, gcloud, cache string
	d                   *daemon
	shown               []string
}

const loginSession = "arn:aws:iam::000000000000:user/PowerUser"

func newLoginHost(t *testing.T) *loginHost {
	t.Helper()
	dir := t.TempDir()
	h := &loginHost{t: t, home: filepath.Join(dir, "isotty"), gcloud: filepath.Join(dir, "gcloud"), cache: filepath.Join(dir, "aws-cache")}
	bin := filepath.Join(dir, "bin")
	for _, d := range []string{h.home, h.gcloud, h.cache, bin} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// aws configure get login_session --profile work
	if err := os.WriteFile(filepath.Join(bin, "aws"), []byte("#!/bin/sh\n[ \"$*\" = 'configure get login_session --profile work' ] || { echo \"unexpected: $*\" >&2; exit 2; }\necho '"+loginSession+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("CLOUDSDK_CONFIG", h.gcloud)
	t.Setenv("AWS_LOGIN_CACHE_DIRECTORY", h.cache)
	if err := wake.Enable(h.home, "hash", "/work/shop"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(aws.HostConfigPath(h.home, "hash"), []byte("profile: work\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	h.d = &daemon{homeDir: h.home, a: &App{stdout: &bytes.Buffer{}}}
	shown := showNotice
	showNotice = func(title, message string) error {
		h.shown = append(h.shown, message)
		return nil
	}
	t.Cleanup(func() { showNotice = shown })
	return h
}

func (h *loginHost) gcloudLogin(at time.Time) {
	h.t.Helper()
	path := filepath.Join(h.gcloud, "credentials.db")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		h.t.Fatal(err)
	}
	if err := os.Chtimes(path, at, at); err != nil {
		h.t.Fatal(err)
	}
}

// awsLogin is a login at at, whose credentials were renewed since.
func (h *loginHost) awsLogin(at time.Time) {
	h.t.Helper()
	sum := sha256.Sum256([]byte(loginSession))
	claims := base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf(`{"iat": %d, "exp": %d}`, at.Unix(), at.Add(15*time.Minute).Unix())))
	cache := fmt.Sprintf(`{"accessToken": {"expiresAt": %q}, "idToken": "e30.%s.sig"}`, time.Now().Add(15*time.Minute).UTC().Format(time.RFC3339), claims)
	if err := os.WriteFile(filepath.Join(h.cache, hex.EncodeToString(sum[:])+".json"), []byte(cache), 0o600); err != nil {
		h.t.Fatal(err)
	}
}

func (h *loginHost) wakeAt(at time.Time) {
	h.t.Helper()
	if _, err := wake.Add(h.home, "hash", wake.Request{Agent: "claude", Session: "s1", At: at, Prompt: "look"}); err != nil {
		h.t.Fatal(err)
	}
}

// told runs the daemon's look at the logins at now, and returns what was
// shown to the human by it.
func (h *loginHost) told(now time.Time) []string {
	h.t.Helper()
	h.shown = nil
	if err := h.d.tellShortLogins(now); err != nil {
		h.t.Fatal(err)
	}
	slices.Sort(h.shown)
	return h.shown
}

func clock(t time.Time) string { return t.Local().Format("01/02 15:04") }

// A login expected to end before a wake is told of once, from 12 hours
// before the wake, and again for a wake after it.
// A login that lasts until the wake is not told of.
func TestTheHumanIsToldOfALoginShortForAWake(t *testing.T) {
	h := newLoginHost(t)
	now := time.Now().Truncate(time.Second)
	hours := func(n int) time.Time { return now.Add(time.Duration(n) * time.Hour) }
	h.gcloudLogin(hours(-20))
	h.awsLogin(hours(-1))
	h.wakeAt(hours(10))
	h.wakeAt(hours(20))

	// gcloud ends in 4 hours, AWS in 11: only gcloud is short for the wake
	// in 10 hours, and the one in 20 is more than 12 hours away.
	want := []string{fmt.Sprintf("the gcloud login is expected to end %s, before the wake of shop at %s. `gcloud auth login` from now on lasts until then.", clock(hours(4)), clock(hours(10)))}
	if got := h.told(now); !slices.Equal(got, want) {
		t.Fatalf("told %q", got)
	}
	if got := h.told(now.Add(5 * time.Minute)); len(got) != 0 {
		t.Fatalf("told a second time: %q", got)
	}

	want = []string{
		fmt.Sprintf("the AWS (profile work) login is expected to end %s, before the wake of shop at %s. `aws login --profile work` from now on lasts until then.", clock(hours(11)), clock(hours(20))),
		fmt.Sprintf("the gcloud login is expected to end %s, before the wake of shop at %s. `gcloud auth login` from now on lasts until then.", clock(hours(4)), clock(hours(20))),
	}
	if got := h.told(hours(19)); !slices.Equal(got, want) {
		t.Fatalf("told %q", got)
	}

	h.gcloudLogin(hours(19))
	h.awsLogin(hours(19))
	if got := h.told(hours(20)); len(got) != 0 {
		t.Fatalf("told of logins that last until the wake: %q", got)
	}
}

// A human who logged out is told so, and a login the human set to 0 is
// one that does not end.
func TestTheHumanIsToldOfALoginThatIsNotThere(t *testing.T) {
	h := newLoginHost(t)
	now := time.Now().Truncate(time.Second)
	h.gcloudLogin(now.Add(-100 * time.Hour))
	h.wakeAt(now.Add(2 * time.Hour))
	if err := os.WriteFile(LoginConfigPath(h.home), []byte("gcloud: 0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got := h.told(now)
	if len(got) != 1 || !strings.HasPrefix(got[0], "AWS (profile work) is logged out, before the wake of shop at ") {
		t.Fatalf("told %q", got)
	}
}
