package forwardrequest

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yazawa/isotty/internal/isotty/host"
	"github.com/yazawa/isotty/internal/isotty/host/review"
)

type fixture struct {
	project string
	queue   *review.Queue
	server  *httptest.Server
	reloads chan struct{}
	events  chan Event
}

func newFixture(t *testing.T) *fixture {
	f := &fixture{project: t.TempDir(), reloads: make(chan struct{}, 8), events: make(chan Event, 8)}
	f.queue = review.For(t.TempDir(), "abc")
	f.server = httptest.NewServer(Handler(f.project, f.queue, func() { f.reloads <- struct{}{} }, func(e Event) error {
		f.events <- e
		return nil
	}))
	t.Cleanup(f.server.Close)
	return f
}

func (f *fixture) request(t *testing.T, r Request) (int, string) {
	body, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.Post(f.server.URL+"/requests", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out bytes.Buffer
	if _, err := out.ReadFrom(resp.Body); err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, out.String()
}

// decide waits for the request to reach the human and decides it.
func (f *fixture) decide(t *testing.T, approve bool, answer string) {
	deadline := time.Now().Add(5 * time.Second)
	for len(f.queue.Pending()) == 0 {
		if time.Now().After(deadline) {
			t.Error("no request reached the human")
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	item := f.queue.Pending()[0]
	shown, err := f.queue.Show(item.ID)
	if err != nil || shown.Ask != review.AskPort || !strings.Contains(shown.Display, "port 8888") || !strings.Contains(shown.Display, "a notebook") {
		t.Errorf("shown = %+v, %v", shown, err)
	}
	if err := f.queue.Decide(item.ID, approve, answer); err != nil {
		t.Error(err)
	}
}

func TestApprovedOnTheHumansPort(t *testing.T) {
	f := newFixture(t)
	go f.decide(t, true, "18888")
	status, body := f.request(t, Request{RemotePort: 8888, Name: "jupyter", Reason: "a notebook"})
	if status != http.StatusOK || !strings.Contains(body, `"local_port":18888`) {
		t.Fatalf("status %d: %s", status, body)
	}
	cfg, err := host.LoadForwardConfig(f.project)
	if err != nil || cfg.Forwards["jupyter"] != (host.Forward{LocalPort: 18888, RemotePort: 8888}) {
		t.Fatalf("forward.yaml = %+v, %v", cfg, err)
	}
	if e := <-f.events; e.LocalPort != 18888 || e.Result != "approved on port 18888" {
		t.Fatalf("event = %+v", e)
	}
	select {
	case <-f.reloads:
	default:
		t.Fatal("the daemon was not asked to hold the forward")
	}

	// The same port again is answered at once, without the human.
	status, body = f.request(t, Request{RemotePort: 8888})
	if status != http.StatusOK || !strings.Contains(body, `"name":"jupyter"`) {
		t.Fatalf("again: %d %s", status, body)
	}
	// Another port under a name in use is refused.
	if status, _ := f.request(t, Request{RemotePort: 9999, Name: "jupyter"}); status != http.StatusConflict {
		t.Fatalf("name in use: %d", status)
	}
}

func TestApprovedOnAFreePort(t *testing.T) {
	f := newFixture(t)
	go f.decide(t, true, "")
	status, body := f.request(t, Request{RemotePort: 8888, Reason: "a notebook"})
	if status != http.StatusOK {
		t.Fatalf("status %d: %s", status, body)
	}
	cfg, err := host.LoadForwardConfig(f.project)
	if err != nil || cfg.Forwards["port-8888"].LocalPort == 0 || cfg.Forwards["port-8888"].RemotePort != 8888 {
		t.Fatalf("forward.yaml = %+v, %v", cfg, err)
	}
}

func TestDeclined(t *testing.T) {
	f := newFixture(t)
	go f.decide(t, false, "")
	status, body := f.request(t, Request{RemotePort: 8888, Reason: "a notebook"})
	if status != http.StatusForbidden || !strings.Contains(body, "declined") {
		t.Fatalf("status %d: %s", status, body)
	}
	if e := <-f.events; e.Result != "declined" {
		t.Fatalf("event = %+v", e)
	}
	cfg, err := host.LoadForwardConfig(f.project)
	if err != nil || len(cfg.Forwards) != 0 {
		t.Fatalf("forward.yaml = %+v, %v", cfg, err)
	}
}

func TestBadRequests(t *testing.T) {
	f := newFixture(t)
	for _, r := range []Request{{RemotePort: 0}, {RemotePort: 70000}, {RemotePort: 80, Name: "Bad Name"}} {
		if status, _ := f.request(t, r); status != http.StatusBadRequest {
			t.Errorf("%+v: %d", r, status)
		}
	}
}
