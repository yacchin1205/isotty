package gmail

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/yazawa/isotty/internal/isotty/host/gateway"
	"github.com/yazawa/isotty/internal/isotty/host/googleuser"
	"github.com/yazawa/isotty/internal/isotty/host/redact"
	"github.com/yazawa/isotty/internal/isotty/host/review"
)

// Mark is one replacement in what the VM receives.
type Mark = redact.Mark

// Delivery is what passes between the relay and the VM for one call: the
// call as the VM made it, the filtered content of a read, or the body of a
// draft as the VM wrote it, and where the filter replaced something in a
// read.
type Delivery struct {
	Draft bool
	// Passed is how a read's answer came to be handed to the VM.
	// Withheld: the human kept it from the VM, and the record carries no
	// content.
	review.Passed
	Withheld bool
	Target   string
	Content  string
	Marks    []Mark
}

const (
	defaultLimit = 20
	maxLimit     = 100
)

var (
	idPattern   = regexp.MustCompile(`^[0-9a-f]{1,32}$`)
	partPattern = regexp.MustCompile(`^[0-9]+(\.[0-9]+)*$`)
)

// relay serves the threads under the pinned labels of one account, every
// answer filtered and recorded. own are the addresses of every account the
// project pins, all of them the human's.
type relay struct {
	api     *api
	account string
	own     []string
	pins    []string
	// approved are the pinned labels whose threads wait for no review,
	// and drafts those in whose threads the VM may write a reply draft.
	approved []string
	drafts   []string
	reviews  *review.Queue
	filter   *redact.Filter
	salt     []byte
	record   func(Delivery) error

	mu     sync.Mutex
	labels []Label
}

// mailbox is an account the project pins: its relay, or why the host does
// not serve it.
type mailbox struct {
	address  string
	relay    *relay
	unserved error
}

// Handler serves reads of the threads under the pinned labels with the
// accounts' consents, which load gives; the host gateway mounts it under
// /gmail. Every answer is passed to record before the VM gets it, and
// withheld when that fails. Reads wait for the human in reviews unless the
// label was approved in advance; the words the human listed there are
// hidden either way.
//
// A read names its account in the query parameter account, which may be
// left out while the project pins one: a thread's id is its mailbox's own.
func Handler(load func(address string) (googleuser.Account, error), cfg ProjectConfig, salt []byte, gitleaksConfig string, reviews *review.Queue, record func(Delivery) error) (http.Handler, error) {
	filter, err := redact.NewFilter(gitleaksConfig)
	if err != nil {
		return nil, err
	}
	var mailboxes []mailbox
	for _, pinned := range cfg.Accounts {
		account, err := load(pinned.Account)
		if err != nil {
			mailboxes = append(mailboxes, mailbox{address: pinned.Account, unserved: err})
			continue
		}
		mailboxes = append(mailboxes, mailbox{address: pinned.Account, relay: &relay{api: newAPI(account), account: pinned.Account, own: cfg.Addresses(), pins: pinned.Labels, approved: pinned.Approved, drafts: pinned.Drafts, reviews: reviews, filter: filter, salt: salt, record: record}})
	}
	of := func(serve func(*relay, http.ResponseWriter, *http.Request)) http.HandlerFunc {
		return func(w http.ResponseWriter, req *http.Request) {
			if r, ok := named(mailboxes, w, req); ok {
				serve(r, w, req)
			}
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /status", func(w http.ResponseWriter, req *http.Request) { status(mailboxes, record, w, req) })
	mux.HandleFunc("GET /threads", of((*relay).threads))
	mux.HandleFunc("GET /count", of((*relay).count))
	mux.HandleFunc("GET /threads/{id}", of((*relay).thread))
	mux.HandleFunc("GET /threads/{id}/messages/{mid}/parts/{part}", of((*relay).attachment))
	mux.HandleFunc("POST /threads/{id}/drafts", of((*relay).createDraft))
	return mux, nil
}

// named returns the relay of the account the request names, or of the only
// one when it names none, and answers the request when there is none.
func named(mailboxes []mailbox, w http.ResponseWriter, req *http.Request) (*relay, bool) {
	address := req.URL.Query().Get("account")
	if address == "" && len(mailboxes) == 1 {
		address = mailboxes[0].address
	}
	var addresses []string
	for _, m := range mailboxes {
		if m.address != address {
			addresses = append(addresses, m.address)
			continue
		}
		if m.unserved != nil {
			gateway.WriteError(w, http.StatusBadGateway, fmt.Sprintf("the host does not serve %s now: %s", address, m.unserved))
			return nil, false
		}
		return m.relay, true
	}
	if address == "" {
		gateway.WriteError(w, http.StatusBadRequest, fmt.Sprintf("several accounts are pinned for this VM; name one with --account: %s", strings.Join(addresses, ", ")))
		return nil, false
	}
	gateway.WriteError(w, http.StatusForbidden, fmt.Sprintf("the account %s is not among those pinned for this VM (%s); ask the human to run `isotty host gmail add --account %s --label <label>` on the host if it should be", address, strings.Join(addresses, ", "), address))
	return nil, false
}

// resolve finds the ids of the pinned labels on first use, so that an
// attach does not depend on Gmail being reachable.
func (r *relay) resolve() ([]Label, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.labels == nil {
		labels, err := r.api.resolveLabels(r.pins)
		if err != nil {
			return nil, err
		}
		r.labels = labels
	}
	return r.labels, nil
}

// resolved are the pinned labels, and answers 502 while they cannot be
// found.
func (r *relay) resolved(w http.ResponseWriter) ([]Label, bool) {
	labels, err := r.resolve()
	if err != nil {
		gateway.WriteError(w, http.StatusBadGateway, err.Error())
		return nil, false
	}
	return labels, true
}

func (r *relay) newView(labels []Label, hidden []string) *view {
	return &view{filter: r.filter, salt: r.salt, own: r.own, labels: labels, hidden: hidden}
}

// accountStatus is what the VM may do in an account, or why the host does
// not serve it.
type accountStatus struct {
	Account string        `json:"account"`
	Labels  []labelStatus `json:"labels,omitempty"`
	Error   string        `json:"error,omitempty"`
}

// labelStatus is a pinned label, whether the reads of its threads wait
// for the human, and whether the VM may write reply drafts in them.
type labelStatus struct {
	Name   string `json:"name"`
	Review bool   `json:"review"`
	Draft  bool   `json:"draft"`
}

// status tells what the human pinned, the accounts' addresses included,
// which the synced config holds as well. An account that does not answer
// is told so beside the others.
func status(mailboxes []mailbox, record func(Delivery) error, w http.ResponseWriter, req *http.Request) {
	var accounts []accountStatus
	for _, m := range mailboxes {
		err := m.unserved
		if err == nil {
			_, err = m.relay.resolve()
		}
		if err != nil {
			accounts = append(accounts, accountStatus{Account: m.address, Error: err.Error()})
			continue
		}
		labels := make([]labelStatus, len(m.relay.pins))
		for i, name := range m.relay.pins {
			labels[i] = labelStatus{Name: name, Review: !slices.Contains(m.relay.approved, name), Draft: slices.Contains(m.relay.drafts, name)}
		}
		accounts = append(accounts, accountStatus{Account: m.address, Labels: labels})
	}
	unreviewed(record, w, req, map[string]any{"accounts": accounts})
}

// unreviewed hands the VM an answer that holds nothing of a mail's text,
// so it does not wait for the human; it is recorded like any other.
func unreviewed(record func(Delivery) error, w http.ResponseWriter, req *http.Request, answer any) {
	rendered, err := renderJSON(answer, nil, "")
	if err != nil {
		gateway.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := record(Delivery{Target: req.URL.RequestURI(), Content: rendered.Content}); err != nil {
		gateway.WriteError(w, http.StatusBadGateway, "the answer is withheld because its audit record could not be written: "+err.Error())
		return
	}
	w.Header().Set("Content-Type", rendered.ContentType)
	w.Write([]byte(rendered.Content))
}

// found is what a list or a count asked Gmail for.
type found struct {
	labels  []Label
	threads []thread
	limit   int
	next    string
}

// threads lists the threads under one pinned label, or under each of them
// merged, newest first.
func (r *relay) threads(w http.ResponseWriter, req *http.Request) {
	f, ok := r.find(w, req)
	if !ok {
		return
	}
	labels, fetched, limit, next := f.labels, f.threads, f.limit, f.next
	// A list waits for no review when none of its threads does.
	approved := !slices.ContainsFunc(fetched, func(t thread) bool { return !under(labels, t, r.approved) })
	r.answer(w, req, approved, func(hidden []string) (review.Rendered, error) {
		// Each summary keeps its own marks, numbered once the list is sorted.
		type listed struct {
			summary threadSummary
			marks   []Mark
		}
		var all []listed
		for _, t := range fetched {
			v := r.newView(labels, hidden)
			all = append(all, listed{v.summary(t), v.marks})
		}
		sort.SliceStable(all, func(i, j int) bool { return all[i].summary.Date > all[j].summary.Date })
		if len(all) > limit {
			all = all[:limit]
		}
		summaries := []threadSummary{}
		var marks []Mark
		for i, l := range all {
			summaries = append(summaries, l.summary)
			for _, m := range l.marks {
				m.Field = fmt.Sprintf("threads[%d].%s", i, m.Field)
				marks = append(marks, m)
			}
		}
		answer := map[string]any{"threads": summaries}
		if next != "" {
			answer["next_page"] = next
		}
		return renderJSON(answer, marks, displayList(summaries, next))
	})
}

// threadCount is a thread without anything a mail says: when its latest
// message came and how many it has.
type threadCount struct {
	ID       string `json:"id"`
	Date     string `json:"date"`
	Messages int    `json:"messages"`
}

// count tells of the threads a list would show only their ids, dates and
// numbers of messages, and does not wait for the human's review: a check
// for new mail has to work while nobody is there to review, and what it
// answers quotes no mail. A search still tells whether a mail matches it,
// which the human accepted by pinning the label for an agent they trust.
func (r *relay) count(w http.ResponseWriter, req *http.Request) {
	f, ok := r.find(w, req)
	if !ok {
		return
	}
	counts := []threadCount{}
	for _, t := range f.threads {
		c := threadCount{ID: t.ID, Messages: len(t.Messages)}
		if len(t.Messages) > 0 {
			c.Date = date(t.Messages[len(t.Messages)-1].InternalDate)
		}
		counts = append(counts, c)
	}
	sort.SliceStable(counts, func(i, j int) bool { return counts[i].Date > counts[j].Date })
	if len(counts) > f.limit {
		counts = counts[:f.limit]
	}
	answer := map[string]any{"threads": counts}
	if f.next != "" {
		answer["next_page"] = f.next
	}
	unreviewed(r.record, w, req, answer)
}

// find reads the threads under one pinned label, or under each of them.
// q is Gmail's search, narrowed by the label id Gmail itself applies, so
// it cannot reach beyond the label.
func (r *relay) find(w http.ResponseWriter, req *http.Request) (found, bool) {
	labels, ok := r.resolved(w)
	if !ok {
		return found{}, false
	}
	query := req.URL.Query()
	for key := range query {
		if key != "account" && key != "label" && key != "q" && key != "limit" && key != "page" {
			gateway.WriteError(w, http.StatusBadRequest, fmt.Sprintf("query parameter %s is not accepted; a list and a count take account, label, q, limit and page", key))
			return found{}, false
		}
	}
	limit := defaultLimit
	if s := query.Get("limit"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 || n > maxLimit {
			gateway.WriteError(w, http.StatusBadRequest, fmt.Sprintf("limit is a number from 1 to %d", maxLimit))
			return found{}, false
		}
		limit = n
	}
	targets := labels
	if name := query.Get("label"); name != "" {
		i := slices.IndexFunc(labels, func(l Label) bool { return l.Name == name })
		if i < 0 {
			gateway.WriteError(w, http.StatusForbidden, fmt.Sprintf("label %s is not among the labels pinned for this VM in %s (%s); ask the human to run `isotty host gmail add --account %s --label %s` on the host", name, r.account, strings.Join(r.pins, ", "), r.account, name))
			return found{}, false
		}
		targets = labels[i : i+1]
	}
	if query.Get("page") != "" && len(targets) != 1 {
		gateway.WriteError(w, http.StatusBadRequest, "page needs label: with several labels pinned, name the one to page through")
		return found{}, false
	}
	var ids []string
	next := ""
	for _, label := range targets {
		params := url.Values{"labelIds": {label.ID}, "maxResults": {strconv.Itoa(limit)}}
		if q := query.Get("q"); q != "" {
			params.Set("q", q)
		}
		if page := query.Get("page"); page != "" {
			params.Set("pageToken", page)
		}
		var answer struct {
			Threads []struct {
				ID string `json:"id"`
			} `json:"threads"`
			NextPageToken string `json:"nextPageToken"`
		}
		if err := r.api.get("/threads", params, &answer); err != nil {
			gateway.WriteError(w, http.StatusBadGateway, err.Error())
			return found{}, false
		}
		for _, t := range answer.Threads {
			if !slices.Contains(ids, t.ID) {
				ids = append(ids, t.ID)
			}
		}
		next = answer.NextPageToken
	}
	var fetched []thread
	for _, id := range ids {
		t, err := r.metadata(id)
		if err != nil {
			gateway.WriteError(w, http.StatusBadGateway, err.Error())
			return found{}, false
		}
		fetched = append(fetched, t)
	}
	if len(targets) != 1 {
		next = ""
	}
	return found{labels: labels, threads: fetched, limit: limit, next: next}, true
}

func (r *relay) metadata(id string) (thread, error) {
	var t thread
	err := r.api.get("/threads/"+id, url.Values{"format": {"metadata"}, "metadataHeaders": {"From", "Subject"}}, &t)
	return t, err
}

// pinnedThread reads the thread and refuses it unless one of its messages
// carries a pinned label. The whole thread is shown then, the human's own
// replies included, which Gmail does not label.
func (r *relay) pinnedThread(w http.ResponseWriter, id, format string, labels []Label) (thread, bool) {
	if !idPattern.MatchString(id) {
		gateway.WriteError(w, http.StatusBadRequest, "a thread id is the hex string the list gives")
		return thread{}, false
	}
	var t thread
	if err := r.api.get("/threads/"+id, url.Values{"format": {format}}, &t); err != nil {
		status := http.StatusBadGateway
		if e, ok := err.(*googleuser.APIError); ok && e.Status == http.StatusNotFound {
			status = http.StatusNotFound
		}
		gateway.WriteError(w, status, err.Error())
		return thread{}, false
	}
	for _, m := range t.Messages {
		for _, label := range labels {
			if slices.Contains(m.LabelIDs, label.ID) {
				return t, true
			}
		}
	}
	gateway.WriteError(w, http.StatusForbidden, fmt.Sprintf("thread %s carries none of the labels pinned for this VM (%s)", id, strings.Join(r.pins, ", ")))
	return thread{}, false
}

func (r *relay) thread(w http.ResponseWriter, req *http.Request) {
	labels, ok := r.resolved(w)
	if !ok {
		return
	}
	t, ok := r.pinnedThread(w, req.PathValue("id"), "full", labels)
	if !ok {
		return
	}
	r.answer(w, req, under(labels, t, r.approved), func(hidden []string) (review.Rendered, error) {
		v := r.newView(labels, hidden)
		out := threadView{ID: t.ID}
		for i, m := range t.Messages {
			view, err := v.message(fmt.Sprintf("messages[%d]", i), m, r.attachmentData)
			if err != nil {
				return review.Rendered{}, err
			}
			out.Messages = append(out.Messages, view)
		}
		return renderJSON(out, v.marks, displayThread(out))
	})
}

func (r *relay) attachmentData(messageID, attachmentID string) ([]byte, error) {
	var answer struct {
		Data string `json:"data"`
	}
	if err := r.api.get("/messages/"+messageID+"/attachments/"+url.PathEscape(attachmentID), nil, &answer); err != nil {
		return nil, err
	}
	return decodeData(answer.Data)
}

// attachment answers with the text of an attachment of a message in a
// pinned thread: a text attachment as it is, a PDF or an image as the text
// extracted on the host, filtered. Nothing else passes, and the file itself
// never does. Parts are named by their part id, which stays the same, where
// Gmail's attachment ids change from one read to the next.
func (r *relay) attachment(w http.ResponseWriter, req *http.Request) {
	labels, ok := r.resolved(w)
	if !ok {
		return
	}
	t, ok := r.pinnedThread(w, req.PathValue("id"), "full", labels)
	if !ok {
		return
	}
	mid, partID := req.PathValue("mid"), req.PathValue("part")
	if !partPattern.MatchString(partID) {
		gateway.WriteError(w, http.StatusBadRequest, "a part is the number the thread lists for the attachment, such as 1 or 1.2")
		return
	}
	i := slices.IndexFunc(t.Messages, func(m message) bool { return m.ID == mid })
	if i < 0 {
		gateway.WriteError(w, http.StatusNotFound, fmt.Sprintf("message %s is not in thread %s", mid, t.ID))
		return
	}
	p := t.Messages[i].Payload.find(partID)
	if p == nil || p.Filename == "" {
		gateway.WriteError(w, http.StatusNotFound, fmt.Sprintf("message %s has no attachment at part %s", mid, partID))
		return
	}
	isPDF := p.MimeType == "application/pdf"
	if !isPDF && !isText(p.MimeType) && !redact.IsImage(p.MimeType) {
		gateway.WriteError(w, http.StatusUnsupportedMediaType, fmt.Sprintf("part %s is %s; only text, PDF and image attachments pass the filter", partID, p.MimeType))
		return
	}
	content, err := partContent(mid, p, r.attachmentData)
	if err != nil {
		gateway.WriteError(w, http.StatusBadGateway, fmt.Sprintf("read part %s: %s", partID, err))
		return
	}
	var text string
	if isText(p.MimeType) {
		if text, err = decodeCharset(p, content); err != nil {
			gateway.WriteError(w, http.StatusUnsupportedMediaType, fmt.Sprintf("part %s: %s", partID, err))
			return
		}
	} else if text, err = redact.ExtractText(content, isPDF); err != nil {
		gateway.WriteError(w, http.StatusBadGateway, fmt.Sprintf("read the text of part %s: %s", partID, err))
		return
	}
	r.answer(w, req, under(labels, t, r.approved), func(hidden []string) (review.Rendered, error) {
		filtered, marks := r.filter.TextHiding(text, hidden)
		return review.Rendered{ContentType: "text/plain; charset=utf-8", Content: filtered, Marks: marks, Display: filtered}, nil
	})
}

func renderJSON(value any, marks []Mark, display string) (review.Rendered, error) {
	body, err := json.Marshal(value)
	if err != nil {
		return review.Rendered{}, err
	}
	return review.Rendered{ContentType: "application/json", Content: string(body), Marks: marks, Display: display}, nil
}

// reviewWait is how long a read waits for the human's review before the VM
// is told to ask for it; the same read again finds the decision.
var reviewWait = review.Life

// under reports whether every pinned label the thread's messages carry is
// among those given, the labels the human approved or those that take
// drafts. A thread under one of them and another is not: what the human
// said of the other holds.
func under(labels []Label, t thread, given []string) bool {
	carried := false
	for _, m := range t.Messages {
		for _, label := range labels {
			if !slices.Contains(m.LabelIDs, label.ID) {
				continue
			}
			if !slices.Contains(given, label.Name) {
				return false
			}
			carried = true
		}
	}
	return carried
}

// answer hands the VM the answer to its read as review.Answer does,
// recorded as a delivery of this relay; approved tells of one that waits
// for no review.
func (r *relay) answer(w http.ResponseWriter, req *http.Request, approved bool, render review.Render) {
	target := req.URL.RequestURI()
	r.reviews.Answer(w, req, approved, reviewWait, render,
		func(rendered review.Rendered, how review.Passed) error {
			return r.record(Delivery{Passed: how, Target: target, Content: rendered.Content, Marks: rendered.Marks})
		},
		func() error { return r.record(Delivery{Withheld: true, Target: target}) })
}
