package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// thing is a VM-side command of the least a command is: it says who it is,
// has the common part put in, and asks the host once.
const thing = `#!/usr/bin/python3
import os
import sys
NAME = 'isotty-thing'
HOST = 'the thing gateway at ' + sys.argv[1]
KEEP = 'Keep your work under /workspace, and tell the human.'
# __ISOTTY_CLIENT__


def service(code, payload):
    if isinstance(payload, dict) and 'message' in payload:
        return f"the service answered {code}: {payload['message']}"


def main():
    print(ask(sys.argv[2], sys.argv[1] + '/items', params={'q': 'a b', 'none': None, 'tag': ['x', 'y'], 'who': 'a@b.example'},
              body={'name': 'n'} if sys.argv[2] == 'POST' else None, describe=service,
              timeout=float(os.environ.get('THING_TIMEOUT', '60')), safe=os.environ.get('THING_SAFE', '')))


run_main(main)
`

func runThing(t *testing.T, base, method string, env ...string) (string, error) {
	t.Helper()
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not available")
	}
	path := filepath.Join(t.TempDir(), "isotty-thing")
	if err := os.WriteFile(path, []byte(Client(thing)), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("python3", path, base, method)
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func TestClientAsksTheHost(t *testing.T) {
	var asked []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		asked = append(asked, r.Method+" "+r.URL.RequestURI()+" "+r.Header.Get("Content-Type")+" "+string(body))
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Write([]byte(`{"ok": true}`))
	}))
	defer server.Close()
	// What has no value is left out of the query, a list is said item by
	// item, and the answer is read as JSON.
	if out, err := runThing(t, server.URL, "GET"); err != nil || out != "{'ok': True}" {
		t.Fatalf("GET = %q, %v", out, err)
	}
	// A body goes as JSON, and no answer is none. A character the command
	// calls safe goes as it is.
	if out, err := runThing(t, server.URL, "POST", "THING_SAFE=@"); err != nil || out != "None" {
		t.Fatalf("POST = %q, %v", out, err)
	}
	want := []string{"GET /items?q=a+b&tag=x&tag=y&who=a%40b.example  ", `POST /items?q=a+b&tag=x&tag=y&who=a@b.example application/json {"name": "n"}`}
	if strings.Join(asked, "\n") != strings.Join(want, "\n") {
		t.Fatalf("asked:\n%s", strings.Join(asked, "\n"))
	}
}

// A command says what kept it from its work in its own name, in words the
// agent can act on, whatever the host answered with.
func TestClientSaysWhyItCouldNot(t *testing.T) {
	answer := func(status int, contentType, body string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", contentType)
			w.WriteHeader(status)
			w.Write([]byte(body))
		}))
	}
	for name, c := range map[string]struct {
		server *httptest.Server
		want   string
	}{
		// A relay does not know the path: that is not the host not
		// serving the command, which the gateway says in its own words.
		"the relay does not know the path":     {httptest.NewServer(http.NotFoundHandler()), "isotty-thing: HTTP 404: 404 page not found"},
		"the relay refuses":                    {answer(403, "application/json", `{"error": "that is not pinned"}`), "isotty-thing: that is not pinned"},
		"the service refuses in its own shape": {answer(422, "application/json", `{"message": "no such field"}`), "isotty-thing: the service answered 422: no such field"},
		"a refusal in no known shape":          {answer(500, "application/json", `{"detail": 1}`), `isotty-thing: HTTP 500: {"detail": 1}`},
		"an answer that is not JSON":           {answer(502, "text/plain", "bad gateway\n"), "isotty-thing: HTTP 502: bad gateway"},
		// What the service behind the host did not find is not the
		// gateway not serving the command.
		"the service does not find it": {answer(404, "text/plain", "Not found: step has no log\n"), "isotty-thing: HTTP 404: Not found: step has no log"},
	} {
		out, err := runThing(t, c.server.URL, "GET")
		c.server.Close()
		if err == nil || !strings.HasPrefix(out, "isotty-thing: ") || !strings.Contains(out, c.want) || strings.Contains(out, "Traceback") {
			t.Errorf("%s = %q, %v", name, out, err)
		}
	}
	// Nothing listens.
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()
	out, err := runThing(t, gone.URL, "GET")
	if err == nil || !strings.HasPrefix(out, "isotty-thing: the thing gateway at "+gone.URL+" is not reachable (") || !strings.Contains(out, "nothing is queued. Keep your work under /workspace, and tell the human.") || strings.Contains(out, "Traceback") {
		t.Errorf("unreachable = %q, %v", out, err)
	}
}

// A host that took what was asked and did not answer in time may have done
// it: the command does not say that nothing happened, nor to ask again.
func TestClientDoesNotCallAnUnansweredRequestUndone(t *testing.T) {
	asked, done := make(chan struct{}, 1), make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked <- struct{}{}
		<-done
	}))
	defer slow.Close()
	defer close(done)
	out, err := runThing(t, slow.URL, "POST", "THING_TIMEOUT=1")
	select {
	case <-asked:
	default:
		t.Fatal("the host was not asked")
	}
	if err == nil || !strings.HasPrefix(out, "isotty-thing: the thing gateway at "+slow.URL+" was asked and did not answer (") || !strings.Contains(out, "may have been done all the same") || strings.Contains(out, "nothing is queued") || strings.Contains(out, "not reachable") || strings.Contains(out, "Traceback") {
		t.Errorf("unanswered = %q, %v", out, err)
	}
}

func TestClientNeedsTheMarkOnce(t *testing.T) {
	for _, script := range []string{"print(1)\n", "# __ISOTTY_CLIENT__\n# __ISOTTY_CLIENT__\n"} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("Client(%q) did not refuse", script)
				}
			}()
			Client(script)
		}()
	}
}
