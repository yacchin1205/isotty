//go:build browser

package browser

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// driver speaks the DevTools protocol to the relay as Playwright does.
type driver struct {
	t    *testing.T
	sock *testSocket
	next int64
}

// call sends a command and returns its result, or the error's message.
func (d *driver) call(session, method string, params any) (json.RawMessage, string) {
	d.t.Helper()
	d.next++
	raw, err := json.Marshal(params)
	if err != nil {
		d.t.Fatal(err)
	}
	out, _ := json.Marshal(message{ID: &d.next, Method: method, Params: raw, SessionID: session})
	if err := d.sock.send(wsText, out, true); err != nil {
		d.t.Fatal(err)
	}
	for {
		_, payload, err := d.sock.receive()
		if err != nil {
			d.t.Fatalf("%s: %v", method, err)
		}
		var m message
		if err := json.Unmarshal(payload, &m); err != nil {
			d.t.Fatal(err)
		}
		if m.ID == nil || *m.ID != d.next {
			continue
		}
		if m.Error != nil {
			var e struct {
				Message string `json:"message"`
			}
			json.Unmarshal(m.Error, &e)
			return nil, e.Message
		}
		return m.Result, ""
	}
}

func (d *driver) must(session, method string, params any) json.RawMessage {
	d.t.Helper()
	result, refusal := d.call(session, method, params)
	if refusal != "" {
		d.t.Fatalf("%s: %s", method, refusal)
	}
	return result
}

// eval runs a script in the page, as Playwright does for most of what it
// does, and returns its value.
func (d *driver) eval(session, expression string) string {
	d.t.Helper()
	var r struct {
		Result struct {
			Value any `json:"value"`
		} `json:"result"`
	}
	if err := json.Unmarshal(d.must(session, "Runtime.evaluate", map[string]any{"expression": expression, "returnByValue": true}), &r); err != nil {
		d.t.Fatal(err)
	}
	return fmt.Sprint(r.Result.Value)
}

// The relay passes a client to a Chrome it started, within the origins:
// what the agent does there works, a move out of them that follows its
// act and a read of the cookies do not, the human's own move does, and
// all of it is recorded.
func TestRelayHoldsTheAgentToTheOrigins(t *testing.T) {
	chromePath := os.Getenv("ISOTTY_TEST_CHROME")
	if chromePath == "" {
		t.Fatal("ISOTTY_TEST_CHROME names no browser")
	}
	// Long enough that a slow machine does not turn the agent's move into
	// the human's; the test says when the human's turn comes.
	follows = time.Minute
	// What the other site is asked for at all, and for its page: a
	// Chrome with a window asks for the page's icon too.
	var outsideHits, outsidePages atomic.Int32
	outside := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		outsideHits.Add(1)
		if r.URL.Path == "/" {
			outsidePages.Add(1)
		}
		fmt.Fprint(w, `<title>outside</title>`)
	}))
	defer outside.Close()
	inside := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "session", Value: "SECRET-LOGIN", HttpOnly: true, Path: "/"})
		fmt.Fprintf(w, `<title>inside</title><a id="link" href="%s/" style="position:absolute;left:20px;top:20px">out</a>
<button id="press" style="position:absolute;left:20px;top:80px" onclick="document.title='pressed'">Press</button>
<input id="field" style="position:absolute;left:20px;top:140px">`, outside.URL)
	}))
	defer inside.Close()
	origin, err := ParseOrigin(inside.URL)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var events []Event
	relay := NewRelay(ProjectConfig{Origins: []string{origin}}, chromePath, []string{"--headless", "--no-sandbox"}, func(e Event) {
		mu.Lock()
		events = append(events, e)
		mu.Unlock()
	})
	server := httptest.NewServer(relay.Handler())
	defer server.Close()

	sock, resp := dialSocket(t, server.URL+"/devtools")
	if resp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("connecting: %d", resp.StatusCode)
	}
	d := &driver{t: t, sock: sock}
	relay.mu.Lock()
	profile := relay.window.chrome.profile
	relay.mu.Unlock()
	if _, err := os.Stat(profile); err != nil {
		t.Fatalf("the window's profile: %v", err)
	}
	if other, _ := http.Get(server.URL + "/devtools"); other.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("a second connection: %d", other.StatusCode)
	}

	var targets struct {
		TargetInfos []struct {
			TargetID string `json:"targetId"`
			Type     string `json:"type"`
		} `json:"targetInfos"`
	}
	json.Unmarshal(d.must("", "Target.getTargets", struct{}{}), &targets)
	var attached struct {
		SessionID string `json:"sessionId"`
	}
	for _, info := range targets.TargetInfos {
		if info.Type == "page" {
			json.Unmarshal(d.must("", "Target.attachToTarget", map[string]any{"targetId": info.TargetID, "flatten": true}), &attached)
		}
	}
	page := attached.SessionID
	if page == "" {
		t.Fatalf("no page among %+v", targets.TargetInfos)
	}
	settle := func() { time.Sleep(400 * time.Millisecond) }
	click := func(x, y int) string {
		for _, kind := range []string{"mousePressed", "mouseReleased"} {
			if _, refusal := d.call(page, "Input.dispatchMouseEvent", map[string]any{"type": kind, "x": x, "y": y, "button": "left", "clickCount": 1}); refusal != "" {
				return refusal
			}
		}
		settle()
		return ""
	}

	// The window opens empty, at none of the origins, and the agent goes
	// to the one its work is at.
	if at := d.eval(page, "location.href"); at != "about:blank" {
		t.Fatalf("the window opened at %s", at)
	}
	d.must(page, "Page.navigate", map[string]any{"url": inside.URL + "/"})
	for deadline := time.Now().Add(5 * time.Second); d.eval(page, "document.title") != "inside"; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("after the agent went to the origin, the window is at %s", d.eval(page, "location.href"))
		}
	}
	if refusal := click(40, 90); refusal != "" || d.eval(page, "document.title") != "pressed" {
		t.Fatalf("a click within the origins: %q, the page says %q", refusal, d.eval(page, "document.title"))
	}
	click(60, 150)
	d.must(page, "Input.insertText", map[string]any{"text": "typed by the agent"})
	if got := d.eval(page, "document.getElementById('field').value + '|' + document.cookie"); got != "typed by the agent|" {
		t.Fatalf("typed, and the cookie the page's script sees: %q", got)
	}
	var shot struct {
		Data string `json:"data"`
	}
	json.Unmarshal(d.must(page, "Page.captureScreenshot", map[string]any{"format": "png"}), &shot)
	if len(shot.Data) < 100 {
		t.Fatalf("a screenshot of %d bytes", len(shot.Data))
	}

	for _, method := range []string{"Storage.getCookies", "Network.getAllCookies"} {
		if _, refusal := d.call("", method, struct{}{}); !strings.Contains(refusal, "isotty: the cookies of this browser stay on the host") {
			t.Fatalf("%s: %q", method, refusal)
		}
	}
	if _, refusal := d.call(page, "Page.navigate", map[string]any{"url": outside.URL + "/"}); !strings.Contains(refusal, "is outside the origins the human named") {
		t.Fatalf("a goto out of the origins: %q", refusal)
	}
	click(30, 28)
	if at := d.eval(page, "location.href"); strings.HasPrefix(at, outside.URL) || outsideHits.Load() != 0 {
		t.Fatalf("after the agent pressed a link out, the tab is at %s and the other site got %d requests", at, outsideHits.Load())
	}

	// The human's own move is let through, and where it leads is theirs.
	d.must(page, "Page.navigate", map[string]any{"url": inside.URL + "/"})
	relay.mu.Lock()
	window := relay.window
	relay.mu.Unlock()
	// The human's turn comes once the relay has seen the tab back.
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		window.mu.Lock()
		back := false
		for _, tab := range window.tabs {
			back = back || tab.url == inside.URL+"/"
		}
		if back {
			window.acted = time.Time{}
		}
		window.mu.Unlock()
		if back {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the relay did not see the tab back within the origins")
		}
	}
	d.eval(page, fmt.Sprintf("location.href = %q", outside.URL+"/"))
	settle()
	if at := d.eval(page, "location.href"); !strings.HasPrefix(at, outside.URL) || outsidePages.Load() != 1 {
		t.Fatalf("after the human's move, the tab is at %s and the other site was asked for its page %d times", at, outsidePages.Load())
	}
	if refusal := click(40, 90); !strings.Contains(refusal, "the human operates it there") {
		t.Fatalf("a click outside the origins: %q", refusal)
	}
	if _, refusal := d.call(page, "Page.reload", struct{}{}); !strings.Contains(refusal, "the human operates it there") {
		t.Fatalf("a reload outside the origins: %q", refusal)
	}
	d.must(page, "Page.navigate", map[string]any{"url": inside.URL + "/"})
	settle()
	if refusal := click(40, 90); refusal != "" {
		t.Fatalf("a click once back within the origins: %q", refusal)
	}

	sock.conn.Close()
	relay.Close("the test ended")
	if _, err := os.Stat(profile); !os.IsNotExist(err) || events[len(events)-1].Problem != "" {
		t.Fatalf("the profile, with its login, is still there (%v): %s", err, events[len(events)-1].Problem)
	}
	var lines []string
	for _, e := range events {
		by := ""
		if e.Kind == "navigate" {
			by = map[bool]string{true: " after the agent's act", false: " not after the agent's act"}[e.ByAgent]
		}
		what := e.What
		if e.Kind == "refused" {
			what, _, _ = strings.Cut(what, ":")
		}
		where := strings.NewReplacer(inside.URL, "IN", outside.URL, "OUT").Replace(e.Where)
		lines = append(lines, strings.TrimSpace(fmt.Sprintf("%s %s %s%s", e.Kind, where, what, by)))
		if e.Kind == "capture" && (e.Size < 100 || !strings.HasPrefix(e.Digest, "sha256:")) {
			t.Errorf("a capture of %d bytes, %s", e.Size, e.Digest)
		}
	}
	want := []string{
		"open  " + origin,
		"navigate IN/  after the agent's act",
		"input IN/ click at (40, 90)",
		"input IN/ click at (60, 150)",
		"input IN/ typed typed by the agent",
		"capture IN/ a picture",
		"refused  Storage.getCookies",
		"refused  Network.getAllCookies",
		"refused IN/ Page.navigate",
		"input IN/ click at (30, 28)",
		"refused OUT/ a move out of the origins that followed the agent's act",
		"navigate IN/  after the agent's act",
		"navigate OUT/  not after the agent's act",
		"refused OUT/ Input.dispatchMouseEvent",
		"refused OUT/ Page.reload",
		"navigate IN/  after the agent's act",
		"input IN/ click at (40, 90)",
		"close  the test ended",
	}
	if strings.Join(lines, "\n") != strings.Join(want, "\n") {
		t.Fatalf("recorded:\n%s\nwant:\n%s", strings.Join(lines, "\n"), strings.Join(want, "\n"))
	}
}
