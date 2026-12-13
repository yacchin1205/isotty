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
	// Reviewed: the human approved the answer in their review. Withheld:
	// they kept it from the VM, and the record carries no content.
	Reviewed bool
	Withheld bool
	// Reviewer gave the answer Score; when the human did not review
	// it, that let it pass in their place.
	Reviewer string
	Score    float64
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

// relay serves the threads under the pinned labels, every answer filtered
// and recorded.
type relay struct {
	api     *api
	account string
	pins    []string
	draft   bool
	approve bool
	reviews *review.Queue
	filter  *redact.Filter
	salt    []byte
	record  func(Delivery) error

	mu     sync.Mutex
	labels []Label
}

// Handler serves reads of the threads under the pinned labels with the
// account's consent; the host gateway mounts it under /gmail. Every answer
// is passed to record before the VM gets it, and withheld when that fails.
// Reads wait for the human in reviews unless the project approved them in
// advance; the words the human listed there are hidden either way.
func Handler(account googleuser.Account, cfg ProjectConfig, salt []byte, reviews *review.Queue, record func(Delivery) error) (http.Handler, error) {
	if account.Address != cfg.Account {
		return nil, fmt.Errorf("the account %s is not the pinned %s", account.Address, cfg.Account)
	}
	if !account.Has(Scopes) {
		return nil, fmt.Errorf("the consent of %s does not cover Gmail; run `isotty host gmail add --account %s` to consent", account.Address, account.Address)
	}
	filter, err := redact.NewFilter()
	if err != nil {
		return nil, err
	}
	r := &relay{api: newAPI(account), account: account.Address, pins: cfg.Labels, draft: cfg.Draft, approve: cfg.Approve, reviews: reviews, filter: filter, salt: salt, record: record}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /status", r.status)
	mux.HandleFunc("GET /threads", r.threads)
	mux.HandleFunc("GET /threads/{id}", r.thread)
	mux.HandleFunc("GET /threads/{id}/messages/{mid}/parts/{part}", r.attachment)
	mux.HandleFunc("POST /threads/{id}/drafts", r.createDraft)
	return mux, nil
}

// resolved finds the ids of the pinned labels on first use, so that an
// attach does not depend on Gmail being reachable, and answers 502 while
// they cannot be found.
func (r *relay) resolved(w http.ResponseWriter) ([]Label, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.labels == nil {
		labels, err := r.api.resolveLabels(r.pins)
		if err != nil {
			gateway.WriteError(w, http.StatusBadGateway, err.Error())
			return nil, false
		}
		r.labels = labels
	}
	return r.labels, true
}

func (r *relay) newView(labels []Label, hidden []string) *view {
	return &view{filter: r.filter, salt: r.salt, account: r.account, labels: labels, hidden: hidden}
}

func (r *relay) status(w http.ResponseWriter, req *http.Request) {
	if _, ok := r.resolved(w); !ok {
		return
	}
	rendered, err := renderJSON(map[string]any{"labels": r.pins, "draft": r.draft, "review": !r.approve}, nil, "")
	if err != nil {
		gateway.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	r.deliver(w, req, rendered, Delivery{})
}

// threads lists the threads under one pinned label, or under each of them
// merged, newest first. q is Gmail's search, narrowed by the label id
// Gmail itself applies, so it cannot reach beyond the label.
func (r *relay) threads(w http.ResponseWriter, req *http.Request) {
	labels, ok := r.resolved(w)
	if !ok {
		return
	}
	query := req.URL.Query()
	for key := range query {
		if key != "label" && key != "q" && key != "limit" && key != "page" {
			gateway.WriteError(w, http.StatusBadRequest, fmt.Sprintf("query parameter %s is not accepted; the list takes label, q, limit and page", key))
			return
		}
	}
	limit := defaultLimit
	if s := query.Get("limit"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 || n > maxLimit {
			gateway.WriteError(w, http.StatusBadRequest, fmt.Sprintf("limit is a number from 1 to %d", maxLimit))
			return
		}
		limit = n
	}
	targets := labels
	if name := query.Get("label"); name != "" {
		i := slices.IndexFunc(labels, func(l Label) bool { return l.Name == name })
		if i < 0 {
			gateway.WriteError(w, http.StatusForbidden, fmt.Sprintf("label %s is not among the labels pinned for this VM (%s); ask the human to run `isotty host gmail add --account <address> --label %s` on the host", name, strings.Join(r.pins, ", "), name))
			return
		}
		targets = labels[i : i+1]
	}
	if query.Get("page") != "" && len(targets) != 1 {
		gateway.WriteError(w, http.StatusBadRequest, "page needs label: with several labels pinned, name the one to page through")
		return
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
			return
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
			return
		}
		fetched = append(fetched, t)
	}
	if len(targets) != 1 {
		next = ""
	}
	r.answer(w, req, func(hidden []string) (review.Rendered, error) {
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
	r.answer(w, req, func(hidden []string) (review.Rendered, error) {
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
	r.answer(w, req, func(hidden []string) (review.Rendered, error) {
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

// answer hands the VM the answer to its read: at once when the project
// approved its reads in advance, and otherwise once the human approved it
// in `isotty review`. The answer is rendered once first, so that one that
// cannot be made fails now and not before the human.
func (r *relay) answer(w http.ResponseWriter, req *http.Request, render review.Render) {
	hidden, err := r.reviews.Hidden()
	if err != nil {
		gateway.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	rendered, err := render(hidden)
	if err != nil {
		gateway.WriteError(w, http.StatusBadGateway, err.Error())
		return
	}
	if r.approve {
		r.deliver(w, req, rendered, Delivery{})
		return
	}
	verdict, render := r.reviews.Screen(req.Context(), req.URL.RequestURI(), rendered, render)
	if verdict.Pass {
		r.deliver(w, req, rendered, Delivery{Reviewer: verdict.Reviewer, Score: verdict.Score})
		return
	}
	// The first read learns at once that the human is asked, so that the
	// agent can tell them; the same read again waits for the decision.
	if id, fresh := r.reviews.Put(req.URL.RequestURI(), render); fresh {
		gateway.WriteError(w, http.StatusConflict, fmt.Sprintf("the answer waits for the human's review (#%d); ask the human now to run `isotty review` in the project on the host, then read it again: that read waits for their decision", id))
		return
	}
	final, outcome, id, err := r.reviews.Wait(req.Context(), req.URL.RequestURI(), render, reviewWait)
	if err != nil {
		gateway.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	switch outcome {
	case review.Approved:
		r.deliver(w, req, final, Delivery{Reviewed: true, Reviewer: final.Reviewer, Score: final.Score})
	case review.Withheld:
		if err := r.record(Delivery{Withheld: true, Target: req.URL.RequestURI()}); err != nil {
			gateway.WriteError(w, http.StatusBadGateway, "the audit record of the refusal could not be written: "+err.Error())
			return
		}
		gateway.WriteError(w, http.StatusForbidden, "the human withheld this answer in their review; do not try to read it another way")
	default:
		gateway.WriteError(w, http.StatusConflict, fmt.Sprintf("the human has not decided on the answer yet (#%d); ask them again to run `isotty review` in the project on the host, and read it again", id))
	}
}

// deliver records the answer and only then gives it to the VM.
func (r *relay) deliver(w http.ResponseWriter, req *http.Request, rendered review.Rendered, how Delivery) {
	how.Target, how.Content, how.Marks = req.URL.RequestURI(), rendered.Content, rendered.Marks
	if err := r.record(how); err != nil {
		gateway.WriteError(w, http.StatusBadGateway, "the answer is withheld because its audit record could not be written: "+err.Error())
		return
	}
	w.Header().Set("Content-Type", rendered.ContentType)
	w.Write([]byte(rendered.Content))
}
