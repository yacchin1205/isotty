package browser

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/yazawa/isotty/internal/isotty/host/gateway"
)

// follows is how long after the agent acted a move of the tab counts as
// following from it: a press that leads elsewhere does so at once, and a
// human who logs in takes longer than this to get to the next page.
var follows = 5 * time.Second

// Reading the cookies wholesale would take the login into the VM, which
// Playwright's storageState does from habit.
var cookieReads = map[string]bool{"Network.getCookies": true, "Network.getAllCookies": true, "Storage.getCookies": true}

// Event is what the relay did or saw, for the record.
type Event struct {
	// Kind is open, navigate, input, capture, refused or close.
	Kind string
	// Where is the page it happened at or went to, without its query.
	Where string
	// What says the rest: the click and its place, the text typed, why
	// something was refused, how the window ended.
	What string
	// ByAgent tells a move that followed the agent's act from one that
	// did not: the human's, or the page's own.
	ByAgent bool
	// Size and Digest are of a picture, or of a recording's frames.
	Size   int
	Digest string
	// Problem is what went wrong on the host as the window closed: its
	// profile, with the login, could not be removed. It names a path of
	// the host, so it is for the host's log and not for the VM's record.
	Problem string
}

// message is one of the DevTools protocol, as far as the relay reads it.
type message struct {
	ID        *int64          `json:"id,omitempty"`
	Method    string          `json:"method,omitempty"`
	Params    json.RawMessage `json:"params,omitempty"`
	SessionID string          `json:"sessionId,omitempty"`
	Result    json.RawMessage `json:"result,omitempty"`
	Error     json.RawMessage `json:"error,omitempty"`
}

// Relay passes Playwright's connection to a Chrome window it opens for
// the project, and holds the agent to the origins.
type Relay struct {
	cfg     ProjectConfig
	launch  func(at string) (*chrome, error)
	onEvent func(Event)

	mu      sync.Mutex
	window  *window
	opening bool
	closed  bool

	// The events wait here for the record, which is slower than the
	// agent; they are written in the order they happened.
	queue   []Event
	queued  *sync.Cond
	drained chan struct{}
}

// NewRelay serves the origins with the Chrome at chromePath. onEvent is
// called for each event in turn, outside the connection.
func NewRelay(cfg ProjectConfig, chromePath string, chromeArgs []string, onEvent func(Event)) *Relay {
	r := &Relay{cfg: cfg, onEvent: onEvent, drained: make(chan struct{})}
	r.launch = func(at string) (*chrome, error) { return launchChrome(chromePath, chromeArgs, at) }
	r.queued = sync.NewCond(&r.mu)
	go r.drain()
	return r
}

func (r *Relay) drain() {
	defer close(r.drained)
	for {
		r.mu.Lock()
		for len(r.queue) == 0 && !r.closed {
			r.queued.Wait()
		}
		if len(r.queue) == 0 {
			r.mu.Unlock()
			return
		}
		event := r.queue[0]
		r.queue = r.queue[1:]
		r.mu.Unlock()
		r.onEvent(event)
	}
}

func (r *Relay) record(event Event) {
	r.mu.Lock()
	r.queue = append(r.queue, event)
	r.mu.Unlock()
	r.queued.Signal()
}

// Update takes the origins as the human changed them. The window was
// opened for the ones before, so it closes.
func (r *Relay) Update(cfg ProjectConfig) {
	r.mu.Lock()
	same := cfg.summary() == r.cfg.summary()
	r.cfg = cfg
	w := r.window
	r.mu.Unlock()
	if !same && w != nil {
		w.end("the origins changed")
	}
}

// Close ends the window, as the gateway ends or the origins are removed,
// and returns once what happened is recorded.
func (r *Relay) Close(reason string) {
	r.mu.Lock()
	w := r.window
	r.mu.Unlock()
	if w != nil {
		w.end(reason)
	}
	r.mu.Lock()
	r.closed = true
	r.mu.Unlock()
	r.queued.Signal()
	<-r.drained
}

// Handler answers GET /status, and GET /devtools with the WebSocket
// Playwright's connectOverCDP speaks.
func (r *Relay) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /status", func(w http.ResponseWriter, req *http.Request) {
		r.mu.Lock()
		open := r.window != nil
		origins := r.cfg.Origins
		r.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"origins": origins, "window": open})
	})
	mux.HandleFunc("GET /devtools", func(w http.ResponseWriter, req *http.Request) {
		win, err := r.connect()
		if err != nil {
			gateway.WriteError(w, http.StatusServiceUnavailable, err.Error())
			return
		}
		sock, err := acceptSocket(w, req)
		if err != nil {
			win.release()
			gateway.WriteError(w, http.StatusBadRequest, "the relay speaks the DevTools protocol over a WebSocket: connect Playwright with chromium.connectOverCDP")
			return
		}
		win.serve(sock)
	})
	return mux
}

// connect returns the window, opened if there is none, and takes its one
// place for a client.
func (r *Relay) connect() (*window, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil, errors.New("the browser relay is ending")
	}
	if r.window == nil {
		if r.opening {
			return nil, errors.New("the browser window is being opened for another connection; one at a time")
		}
		// The browser is started and asked without the lock: one that
		// fails to start ends its window, which takes the lock.
		r.opening = true
		cfg := r.cfg
		r.mu.Unlock()
		w, err := r.open(cfg)
		r.mu.Lock()
		r.opening = false
		if err == nil && r.closed {
			err = errors.Join(errors.New("the browser relay is ending"), w.chrome.close())
		}
		if err != nil {
			return nil, err
		}
		r.window = w
		r.queue = append(r.queue, Event{Kind: "open", What: strings.Join(cfg.Origins, ", ")})
		r.queued.Signal()
	}
	if r.window.taken {
		return nil, errors.New("another connection drives the browser; one at a time")
	}
	r.window.taken = true
	return r.window, nil
}

// open starts a browser and has the relay watch it.
func (r *Relay) open(cfg ProjectConfig) (*window, error) {
	// The window goes to the first origin once the relay watches it, so
	// that nothing it loads goes unseen.
	c, err := r.launch("about:blank")
	if err != nil {
		return nil, err
	}
	w := &window{relay: r, cfg: cfg, opening: cfg.Origins[0] + "/", chrome: c, gone: make(chan struct{}), answers: map[int64]chan message{}, mine: map[string]string{}, asked: map[int64]string{}, tabs: map[string]*tab{}}
	go w.read()
	if err := w.watch(); err != nil {
		w.end("")
		return nil, fmt.Errorf("the browser did not start: %w", err)
	}
	return w, nil
}

// tab is a page of the window: its main frame and where that is.
type tab struct {
	frame string
	url   string
}

// client is Playwright's connection. It has a browser session of its own
// in Chrome, so that what it attached ends with it.
type client struct {
	socket  *socket
	session string
	// pages maps its sessions to the tabs they drive.
	pages map[string]string
	// shots are the screenshots asked for and not yet answered.
	shots map[string]bool
	// A recording's frames, counted until it stops.
	frames     int
	frameBytes int
	frameHash  hash.Hash
	// typed gathers the text of key after key into one event.
	typed      strings.Builder
	typedAt    string
	typedTimer *time.Timer
}

type window struct {
	relay *Relay
	cfg   ProjectConfig // the origins it was opened for
	// opening is where the relay sends the window as it opens, until it
	// is there.
	opening string
	sent    bool
	chrome  *chrome
	wmu     sync.Mutex // one message at a time to Chrome
	once    sync.Once

	// gone is closed when the browser's pipe ends.
	gone chan struct{}

	mu      sync.Mutex
	taken   bool
	nextID  int64
	answers map[int64]chan message // to the relay's own commands outside a session
	guard   string                 // the relay's browser session
	mine    map[string]string      // the relay's page sessions, and their tabs
	asked   map[int64]string       // frame trees asked for, by session
	tabs    map[string]*tab
	client  *client
	acted   time.Time
}

func (w *window) send(m message) error {
	raw, err := json.Marshal(m)
	if err != nil {
		return err
	}
	w.wmu.Lock()
	defer w.wmu.Unlock()
	return w.chrome.send(raw)
}

// call sends a command of the relay's own outside any session and waits
// for its answer.
func (w *window) call(method string, params any) (message, error) {
	raw, err := json.Marshal(params)
	if err != nil {
		return message{}, err
	}
	answer := make(chan message, 1)
	w.mu.Lock()
	w.nextID++
	id := w.nextID
	w.answers[id] = answer
	w.mu.Unlock()
	if err := w.send(message{ID: &id, Method: method, Params: raw}); err != nil {
		return message{}, err
	}
	select {
	case m := <-answer:
		if m.Error != nil {
			return message{}, fmt.Errorf("%s: %s", method, m.Error)
		}
		return m, nil
	case <-w.gone:
		return message{}, fmt.Errorf("%s: the browser ended", method)
	case <-time.After(30 * time.Second):
		return message{}, fmt.Errorf("%s: the browser did not answer", method)
	}
}

// tell sends a command of the relay's own in one of its sessions; its
// answer comes to watching.
func (w *window) tell(session, method string, params any) (int64, error) {
	raw, err := json.Marshal(params)
	if err != nil {
		return 0, err
	}
	w.mu.Lock()
	w.nextID++
	id := w.nextID
	w.mu.Unlock()
	return id, w.send(message{ID: &id, Method: method, Params: raw, SessionID: session})
}

// watch gives the relay a browser session of its own and has Chrome tell
// it of every tab.
func (w *window) watch() error {
	answer, err := w.call("Target.attachToBrowserTarget", struct{}{})
	if err != nil {
		return err
	}
	var result struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(answer.Result, &result); err != nil {
		return err
	}
	w.mu.Lock()
	w.guard = result.SessionID
	w.mu.Unlock()
	_, err = w.tell(result.SessionID, "Target.setDiscoverTargets", map[string]any{"discover": true})
	return err
}

// read takes what Chrome sends: the relay's own, by its sessions, and the
// rest for the client.
func (w *window) read() {
	for {
		raw, err := w.chrome.receive()
		if err != nil {
			close(w.gone)
			w.end("the human closed the browser")
			return
		}
		var m message
		if err := json.Unmarshal(raw, &m); err != nil {
			w.end("the browser sent what is no message: " + err.Error())
			return
		}
		w.mu.Lock()
		_, page := w.mine[m.SessionID]
		own := m.SessionID == w.guard || page
		c := w.client
		var answer chan message
		if m.SessionID == "" && m.ID != nil {
			answer = w.answers[*m.ID]
			delete(w.answers, *m.ID)
		}
		w.mu.Unlock()
		switch {
		case answer != nil:
			answer <- m
		case m.SessionID == "":
		case own:
			w.watching(m)
		case c != nil:
			w.toClient(c, m, raw)
		}
	}
}

func web(raw string) bool {
	return strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://")
}

// place is a URL for the record: without the query and the fragment,
// where a login's codes travel.
func place(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || !web(raw) {
		return ""
	}
	return originOf(u) + u.EscapedPath()
}

// watching handles what comes in the relay's own sessions: the tabs as
// they come and go, where each is, and each document a tab asks for.
func (w *window) watching(m message) {
	switch m.Method {
	case "Target.targetCreated":
		var p struct {
			TargetInfo struct {
				TargetID string `json:"targetId"`
				Type     string `json:"type"`
			} `json:"targetInfo"`
		}
		if json.Unmarshal(m.Params, &p) != nil || p.TargetInfo.Type != "page" {
			return
		}
		w.mu.Lock()
		w.tabs[p.TargetInfo.TargetID] = &tab{}
		w.mu.Unlock()
		w.tell(w.guard, "Target.attachToTarget", map[string]any{"targetId": p.TargetInfo.TargetID, "flatten": true})
	case "Target.attachedToTarget":
		var p struct {
			SessionID  string `json:"sessionId"`
			TargetInfo struct {
				TargetID string `json:"targetId"`
			} `json:"targetInfo"`
		}
		if json.Unmarshal(m.Params, &p) != nil {
			return
		}
		w.mu.Lock()
		w.mine[p.SessionID] = p.TargetInfo.TargetID
		w.mu.Unlock()
		w.tell(p.SessionID, "Page.enable", struct{}{})
		if id, err := w.tell(p.SessionID, "Page.getFrameTree", struct{}{}); err == nil {
			w.mu.Lock()
			w.asked[id] = p.SessionID
			w.mu.Unlock()
		}
		w.tell(p.SessionID, "Fetch.enable", map[string]any{"patterns": []map[string]string{{"urlPattern": "*", "resourceType": "Document", "requestStage": "Request"}}})
		w.mu.Lock()
		first := !w.sent
		w.sent = true
		w.mu.Unlock()
		if first {
			w.tell(p.SessionID, "Page.navigate", map[string]any{"url": w.opening})
		}
	case "Target.targetDestroyed":
		var p struct {
			TargetID string `json:"targetId"`
		}
		if json.Unmarshal(m.Params, &p) != nil {
			return
		}
		w.mu.Lock()
		_, known := w.tabs[p.TargetID]
		delete(w.tabs, p.TargetID)
		left := len(w.tabs)
		w.mu.Unlock()
		if known && left == 0 {
			go w.end("the human closed the window")
		}
	case "Page.frameNavigated":
		var p struct {
			Frame struct {
				ID       string `json:"id"`
				ParentID string `json:"parentId"`
				URL      string `json:"url"`
			} `json:"frame"`
		}
		if json.Unmarshal(m.Params, &p) != nil || p.Frame.ParentID != "" {
			return
		}
		w.mu.Lock()
		t := w.tabs[w.mine[m.SessionID]]
		if t != nil {
			t.frame, t.url = p.Frame.ID, p.Frame.URL
		}
		byAgent := time.Since(w.acted) < follows
		opened := w.opening == p.Frame.URL
		if opened {
			w.opening = ""
		}
		w.mu.Unlock()
		// The open event tells of the window's first page.
		if where := place(p.Frame.URL); where != "" && !opened {
			w.relay.record(Event{Kind: "navigate", Where: where, ByAgent: byAgent})
		}
	case "Fetch.requestPaused":
		var p struct {
			RequestID string `json:"requestId"`
			FrameID   string `json:"frameId"`
			Request   struct {
				URL string `json:"url"`
			} `json:"request"`
		}
		if json.Unmarshal(m.Params, &p) != nil {
			return
		}
		w.mu.Lock()
		t := w.tabs[w.mine[m.SessionID]]
		main := t == nil || t.frame == "" || t.frame == p.FrameID
		held := main && web(p.Request.URL) && !w.cfg.Within(p.Request.URL) && time.Since(w.acted) < follows
		w.mu.Unlock()
		if held {
			w.tell(m.SessionID, "Fetch.failRequest", map[string]any{"requestId": p.RequestID, "errorReason": "BlockedByClient"})
			w.relay.record(Event{Kind: "refused", Where: place(p.Request.URL), What: "a move out of the origins that followed the agent's act"})
			return
		}
		w.tell(m.SessionID, "Fetch.continueRequest", map[string]any{"requestId": p.RequestID})
	case "":
		if m.ID == nil {
			return
		}
		w.mu.Lock()
		session, ok := w.asked[*m.ID]
		delete(w.asked, *m.ID)
		t := w.tabs[w.mine[session]]
		w.mu.Unlock()
		var r struct {
			FrameTree struct {
				Frame struct {
					ID  string `json:"id"`
					URL string `json:"url"`
				} `json:"frame"`
			} `json:"frameTree"`
		}
		if ok && t != nil && json.Unmarshal(m.Result, &r) == nil {
			w.mu.Lock()
			if t.frame == "" {
				t.frame, t.url = r.FrameTree.Frame.ID, r.FrameTree.Frame.URL
			}
			// Chrome may answer only once the window is at its first
			// page, and then tells of no move there.
			if r.FrameTree.Frame.URL == w.opening {
				w.opening = ""
			}
			w.mu.Unlock()
		}
	}
}

// serve passes a client's connection until it ends.
func (w *window) serve(sock *socket) {
	defer sock.Close()
	defer w.release()
	answer, err := w.call("Target.attachToBrowserTarget", struct{}{})
	if err != nil {
		return
	}
	var result struct {
		SessionID string `json:"sessionId"`
	}
	if json.Unmarshal(answer.Result, &result) != nil {
		return
	}
	c := &client{socket: sock, session: result.SessionID, pages: map[string]string{}, shots: map[string]bool{}, frameHash: sha256.New()}
	w.mu.Lock()
	w.client = c
	w.mu.Unlock()
	defer func() {
		w.mu.Lock()
		w.client = nil
		w.mu.Unlock()
		w.typed(c)
		w.recorded(c)
		// What the client attached ends with its session.
		w.call("Target.detachFromTarget", map[string]any{"sessionId": c.session})
	}()
	for {
		raw, err := sock.read()
		if err != nil {
			return
		}
		var m message
		if err := json.Unmarshal(raw, &m); err != nil {
			return
		}
		if refusal := w.rule(c, m); refusal != "" {
			body, _ := json.Marshal(map[string]any{"code": -32000, "message": "isotty: " + refusal})
			out, _ := json.Marshal(message{ID: m.ID, SessionID: m.SessionID, Error: body})
			if sock.write(out) != nil {
				return
			}
			continue
		}
		if m.SessionID == "" {
			m.SessionID = c.session
		}
		if w.send(m) != nil {
			return
		}
	}
}

func (w *window) release() {
	w.mu.Lock()
	w.taken = false
	w.mu.Unlock()
}

// rule reads what the client sends, notes what it does, and returns why
// it is refused, or "".
func (w *window) rule(c *client, m message) string {
	if cookieReads[m.Method] {
		w.typed(c)
		w.relay.record(Event{Kind: "refused", What: m.Method + ": reading the cookies"})
		return "the cookies of this browser stay on the host, the login among them; storageState() and cookies() are not served"
	}
	var p struct {
		URL  string  `json:"url"`
		Type string  `json:"type"`
		X    float64 `json:"x"`
		Y    float64 `json:"y"`
		Key  string  `json:"key"`
		Text string  `json:"text"`
	}
	json.Unmarshal(m.Params, &p)
	goes := m.Method == "Page.navigate" || m.Method == "Target.createTarget"
	acts := goes || strings.HasPrefix(m.Method, "Input.") || m.Method == "Page.reload" || m.Method == "Page.navigateToHistoryEntry"
	if !acts {
		w.mu.Lock()
		if m.Method == "Page.captureScreenshot" && m.ID != nil {
			c.shots[fmt.Sprintf("%s %d", m.SessionID, *m.ID)] = true
		}
		w.mu.Unlock()
		if m.Method == "Page.stopScreencast" {
			w.typed(c)
			w.recorded(c)
		}
		return ""
	}
	w.mu.Lock()
	t := w.tabs[c.pages[m.SessionID]]
	at := ""
	if t != nil {
		at = t.url
	}
	origins := strings.Join(w.cfg.Origins, ", ")
	var refusal string
	switch {
	case goes && web(p.URL) && !w.cfg.Within(p.URL):
		refusal = fmt.Sprintf("%s is outside the origins the human named for this browser (%s)", place(p.URL), origins)
	case !goes && web(at) && !w.cfg.Within(at):
		refusal = fmt.Sprintf("the tab is at %s, outside the origins the human named (%s): the human operates it there, as for a login. Go on once it is back, or go to a page within the origins", place(at), origins)
	default:
		w.acted = time.Now()
	}
	w.mu.Unlock()
	if refusal != "" {
		w.typed(c)
		w.relay.record(Event{Kind: "refused", Where: place(at), What: m.Method + ": " + refusal})
		return refusal
	}
	text := p.Text
	switch {
	case m.Method == "Input.dispatchKeyEvent" && (p.Type == "keyDown" || p.Type == "rawKeyDown") && text == "":
		w.typed(c)
		w.relay.record(Event{Kind: "input", Where: place(at), What: "key " + p.Key})
	case m.Method == "Input.dispatchMouseEvent" && p.Type == "mousePressed":
		w.typed(c)
		w.relay.record(Event{Kind: "input", Where: place(at), What: fmt.Sprintf("click at (%.0f, %.0f)", p.X, p.Y)})
	case (m.Method == "Input.insertText" || m.Method == "Input.dispatchKeyEvent") && text != "":
		w.mu.Lock()
		c.typed.WriteString(text)
		c.typedAt = place(at)
		if c.typedTimer != nil {
			c.typedTimer.Stop()
		}
		c.typedTimer = time.AfterFunc(time.Second, func() { w.typed(c) })
		w.mu.Unlock()
	}
	return ""
}

// typed records the text gathered so far as one event.
func (w *window) typed(c *client) {
	w.mu.Lock()
	text, at := c.typed.String(), c.typedAt
	c.typed.Reset()
	w.mu.Unlock()
	if text != "" {
		w.relay.record(Event{Kind: "input", Where: at, What: "typed " + text})
	}
}

// recorded records the frames a recording handed over so far.
func (w *window) recorded(c *client) {
	w.mu.Lock()
	frames, size, digest := c.frames, c.frameBytes, hex.EncodeToString(c.frameHash.Sum(nil))
	c.frames, c.frameBytes = 0, 0
	c.frameHash.Reset()
	w.mu.Unlock()
	if frames > 0 {
		w.relay.record(Event{Kind: "capture", What: fmt.Sprintf("a recording of %d frames", frames), Size: size, Digest: "sha256:" + digest})
	}
}

// toClient passes a message of Chrome's to the client, noting the pages
// it attached and the pictures it gets.
func (w *window) toClient(c *client, m message, raw []byte) {
	switch {
	case m.Method == "Target.attachedToTarget":
		var p struct {
			SessionID  string `json:"sessionId"`
			TargetInfo struct {
				TargetID string `json:"targetId"`
			} `json:"targetInfo"`
		}
		if json.Unmarshal(m.Params, &p) == nil {
			w.mu.Lock()
			c.pages[p.SessionID] = p.TargetInfo.TargetID
			w.mu.Unlock()
		}
	case m.Method == "Page.screencastFrame":
		var p struct {
			Data string `json:"data"`
		}
		if json.Unmarshal(m.Params, &p) == nil {
			if frame, err := base64.StdEncoding.DecodeString(p.Data); err == nil {
				w.mu.Lock()
				c.frames++
				c.frameBytes += len(frame)
				c.frameHash.Write(frame)
				w.mu.Unlock()
			}
		}
	case m.ID != nil:
		key := fmt.Sprintf("%s %d", m.SessionID, *m.ID)
		w.mu.Lock()
		shot := c.shots[key]
		delete(c.shots, key)
		t := w.tabs[c.pages[m.SessionID]]
		at := ""
		if t != nil {
			at = t.url
		}
		w.mu.Unlock()
		var r struct {
			Data string `json:"data"`
		}
		if shot && json.Unmarshal(m.Result, &r) == nil {
			if picture, err := base64.StdEncoding.DecodeString(r.Data); err == nil {
				w.typed(c)
				sum := sha256.Sum256(picture)
				w.relay.record(Event{Kind: "capture", Where: place(at), What: "a picture", Size: len(picture), Digest: "sha256:" + hex.EncodeToString(sum[:])})
			}
		}
	}
	// The client knows its browser session as the connection itself.
	if m.SessionID == c.session {
		m.SessionID = ""
		stripped, err := json.Marshal(m)
		if err != nil {
			return
		}
		raw = stripped
	}
	c.socket.write(raw)
}

// end closes the window and its browser, the profile and the login with
// it. A window that never became the relay's has nothing to record.
func (w *window) end(reason string) {
	w.once.Do(func() {
		w.relay.mu.Lock()
		was := w.relay.window == w
		if was {
			w.relay.window = nil
		}
		w.relay.mu.Unlock()
		w.mu.Lock()
		c := w.client
		w.mu.Unlock()
		if c != nil {
			c.socket.Close()
		}
		err := w.chrome.close()
		if was {
			event := Event{Kind: "close", What: reason}
			if err != nil {
				event.Problem = err.Error()
			}
			w.relay.record(event)
		}
	})
}
