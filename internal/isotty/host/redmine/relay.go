package redmine

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/yazawa/isotty/internal/isotty/host/gateway"
	"github.com/yazawa/isotty/internal/isotty/host/redact"
	"github.com/yazawa/isotty/internal/isotty/host/review"
)

// maxAttachment bounds what is downloaded for one attachment.
const maxAttachment = 50 << 20

// issueListParams are the query parameters the VM may pass to the issue
// list; project_id and subproject_id are the relay's.
var issueListParams = map[string]bool{"status_id": true, "tracker_id": true, "sort": true, "limit": true, "offset": true}

// relay serves the pinned projects, every answer filtered and recorded.
type relay struct {
	api     *api
	cfg     HostConfig
	pins    []string
	approve bool
	reviews *review.Queue
	filter  *Filter
	record  func(Delivery) error

	mu       sync.Mutex
	resolved []Project
}

// Delivery is what the relay hands the VM for one read: the read as the
// VM asked for it, the filtered content and where the filter replaced
// something in it.
type Delivery struct {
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

// Handler serves reads of the pinned projects with the host key; the host
// gateway mounts it under /redmine. Every answer is passed to record
// before the VM gets it, and withheld when that fails. Reads but status
// wait for the human in reviews unless the project approved them in
// advance; the words the human listed there are hidden either way.
func Handler(cfg HostConfig, pins ProjectConfig, salt []byte, reviews *review.Queue, record func(Delivery) error) (http.Handler, error) {
	filter, err := NewFilter(salt)
	if err != nil {
		return nil, err
	}
	r := &relay{api: newAPI(cfg), cfg: cfg, pins: pins.Projects, approve: pins.Approve, reviews: reviews, filter: filter, record: record}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /status", r.status)
	mux.HandleFunc("GET /projects/{identifier}", r.project)
	mux.HandleFunc("GET /projects/{identifier}/issues", r.issues)
	mux.HandleFunc("GET /issues/{id}", r.issue)
	mux.HandleFunc("GET /issues/{id}/attachments/{aid}/download", r.issueAttachment)
	mux.HandleFunc("GET /projects/{identifier}/wiki", r.wikiIndex)
	mux.HandleFunc("GET /projects/{identifier}/wiki/{title}", r.wikiPage)
	mux.HandleFunc("GET /projects/{identifier}/wiki/{title}/attachments/{aid}/download", r.wikiAttachment)
	return mux, nil
}

// projects reads the pinned projects from the Redmine on first use, so
// that an attach does not depend on the Redmine being reachable, and
// answers 502 while they cannot be read.
func (r *relay) projects(w http.ResponseWriter) ([]Project, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.resolved == nil {
		var projects []Project
		for _, identifier := range r.pins {
			project, err := r.api.project(identifier)
			if err != nil {
				gateway.WriteError(w, http.StatusBadGateway, err.Error())
				return nil, false
			}
			projects = append(projects, project)
		}
		r.resolved = projects
	}
	return r.resolved, true
}

func (r *relay) status(w http.ResponseWriter, req *http.Request) {
	projects, ok := r.projects(w)
	if !ok {
		return
	}
	body, err := json.Marshal(map[string]any{"url": r.cfg.URL, "projects": projects, "review": !r.approve})
	if err != nil {
		gateway.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	// The status holds the projects the human pinned, so it does not wait
	// for the review; the words they hid are hidden here too.
	hidden, err := r.reviews.Hidden()
	if err != nil {
		gateway.WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	filtered, marks, err := r.filter.JSON(body, hidden)
	if err != nil {
		gateway.WriteError(w, http.StatusBadGateway, err.Error())
		return
	}
	r.deliver(w, req, review.Rendered{ContentType: "application/json", Content: string(filtered), Marks: marks}, Delivery{})
}

// pinned returns the pinned project named in the path, or answers 403.
func (r *relay) pinned(w http.ResponseWriter, identifier string) (string, bool) {
	if slices.Contains(r.pins, identifier) {
		return identifier, true
	}
	gateway.WriteError(w, http.StatusForbidden, fmt.Sprintf("project %s is not among the projects pinned for this VM (%s); ask the human to run `isotty host redmine add --project %s` on the host", identifier, r.identifiers(), identifier))
	return "", false
}

func (r *relay) identifiers() string {
	return strings.Join(r.pins, ", ")
}

// fetch reads a JSON path from the Redmine and answers the VM with it,
// filtered, laid out for the review by display. prepare sees the raw
// answer first and may refuse or trim it.
func (r *relay) fetch(w http.ResponseWriter, req *http.Request, path string, params url.Values, prepare func([]byte) ([]byte, error), display func(map[string]any) string) {
	body, status, err := r.api.get(path, params)
	if err != nil {
		gateway.WriteError(w, http.StatusBadGateway, "the Redmine could not be reached: "+err.Error())
		return
	}
	if status != http.StatusOK {
		gateway.WriteError(w, status, fmt.Sprintf("the Redmine answered %d", status))
		return
	}
	if prepare != nil {
		if body, err = prepare(body); err != nil {
			gateway.WriteError(w, http.StatusForbidden, err.Error())
			return
		}
	}
	r.answer(w, req, func(hidden []string) (review.Rendered, error) {
		filtered, marks, err := r.filter.JSON(body, hidden)
		if err != nil {
			return review.Rendered{}, err
		}
		var answer map[string]any
		if err := json.Unmarshal(filtered, &answer); err != nil {
			return review.Rendered{}, err
		}
		return review.Rendered{ContentType: "application/json", Content: string(filtered), Marks: marks, Display: display(answer)}, nil
	})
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

func (r *relay) project(w http.ResponseWriter, req *http.Request) {
	project, ok := r.pinned(w, req.PathValue("identifier"))
	if !ok {
		return
	}
	r.fetch(w, req, "/projects/"+url.PathEscape(project)+".json", nil, nil, displayJSON)
}

func (r *relay) issues(w http.ResponseWriter, req *http.Request) {
	project, ok := r.pinned(w, req.PathValue("identifier"))
	if !ok {
		return
	}
	params := url.Values{"project_id": {project}, "subproject_id": {"!*"}}
	for key, values := range req.URL.Query() {
		if !issueListParams[key] {
			gateway.WriteError(w, http.StatusBadRequest, fmt.Sprintf("query parameter %s is not accepted; the list takes status_id, tracker_id, sort, limit and offset", key))
			return
		}
		params[key] = values
	}
	r.fetch(w, req, "/issues.json", params, nil, displayIssues)
}

// issueProject reads which project an issue belongs to and refuses one
// outside the pin; the issue is numbered across the whole Redmine.
func (r *relay) issueProject(projects []Project, body []byte) error {
	var answer struct {
		Issue struct {
			ID      int `json:"id"`
			Project struct {
				ID int `json:"id"`
			} `json:"project"`
		} `json:"issue"`
	}
	if err := json.Unmarshal(body, &answer); err != nil {
		return fmt.Errorf("the Redmine answered something that is not an issue: %w", err)
	}
	for _, project := range projects {
		if project.ID == answer.Issue.Project.ID {
			return nil
		}
	}
	return fmt.Errorf("issue #%d belongs to a project that is not pinned for this VM (%s)", answer.Issue.ID, r.identifiers())
}

func (r *relay) issue(w http.ResponseWriter, req *http.Request) {
	id, err := strconv.Atoi(req.PathValue("id"))
	if err != nil {
		gateway.WriteError(w, http.StatusBadRequest, "the issue id is a number")
		return
	}
	projects, ok := r.projects(w)
	if !ok {
		return
	}
	r.fetch(w, req, "/issues/"+strconv.Itoa(id)+".json", url.Values{"include": {"children,relations,journals,attachments,watchers"}}, func(body []byte) ([]byte, error) {
		return r.pinnedIssue(projects, body)
	}, displayIssue)
}

// pinnedIssue refuses an issue outside the pin and drops the subjects of
// its children: a child may be in another project, a subproject included,
// and is read on its own, where the pin is checked, by its number.
func (r *relay) pinnedIssue(projects []Project, body []byte) ([]byte, error) {
	if err := r.issueProject(projects, body); err != nil {
		return nil, err
	}
	var answer map[string]any
	if err := json.Unmarshal(body, &answer); err != nil {
		return nil, fmt.Errorf("the Redmine answered something that is not an issue: %w", err)
	}
	issue, ok := answer["issue"].(map[string]any)
	if !ok {
		return nil, errors.New("the Redmine answered something that is not an issue")
	}
	dropChildSubjects(issue)
	return json.Marshal(answer)
}

func dropChildSubjects(issue map[string]any) {
	children, _ := issue["children"].([]any)
	for _, child := range children {
		if c, ok := child.(map[string]any); ok {
			delete(c, "subject")
			dropChildSubjects(c)
		}
	}
}

func (r *relay) wikiIndex(w http.ResponseWriter, req *http.Request) {
	project, ok := r.pinned(w, req.PathValue("identifier"))
	if !ok {
		return
	}
	r.fetch(w, req, "/projects/"+url.PathEscape(project)+"/wiki/index.json", nil, nil, displayWikiIndex)
}

func (r *relay) wikiPage(w http.ResponseWriter, req *http.Request) {
	project, ok := r.pinned(w, req.PathValue("identifier"))
	if !ok {
		return
	}
	r.fetch(w, req, "/projects/"+url.PathEscape(project)+"/wiki/"+url.PathEscape(req.PathValue("title"))+".json", url.Values{"include": {"attachments"}}, nil, displayWikiPage)
}

// attachment is what the relay needs of an attachment listed on an issue
// or a wiki page.
type attachment struct {
	ID          int    `json:"id"`
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	ContentURL  string `json:"content_url"`
}

func (r *relay) issueAttachment(w http.ResponseWriter, req *http.Request) {
	id, err := strconv.Atoi(req.PathValue("id"))
	if err != nil {
		gateway.WriteError(w, http.StatusBadRequest, "the issue id is a number")
		return
	}
	projects, ok := r.projects(w)
	if !ok {
		return
	}
	body, status, err := r.api.get("/issues/"+strconv.Itoa(id)+".json", url.Values{"include": {"attachments"}})
	if !r.fetched(w, status, err) {
		return
	}
	if err := r.issueProject(projects, body); err != nil {
		gateway.WriteError(w, http.StatusForbidden, err.Error())
		return
	}
	var answer struct {
		Issue struct {
			Attachments []attachment `json:"attachments"`
		} `json:"issue"`
	}
	if err := json.Unmarshal(body, &answer); err != nil {
		gateway.WriteError(w, http.StatusBadGateway, "the Redmine answered something that is not an issue: "+err.Error())
		return
	}
	r.serveAttachment(w, req, answer.Issue.Attachments)
}

func (r *relay) wikiAttachment(w http.ResponseWriter, req *http.Request) {
	project, ok := r.pinned(w, req.PathValue("identifier"))
	if !ok {
		return
	}
	body, status, err := r.api.get("/projects/"+url.PathEscape(project)+"/wiki/"+url.PathEscape(req.PathValue("title"))+".json", url.Values{"include": {"attachments"}})
	if !r.fetched(w, status, err) {
		return
	}
	var answer struct {
		WikiPage struct {
			Attachments []attachment `json:"attachments"`
		} `json:"wiki_page"`
	}
	if err := json.Unmarshal(body, &answer); err != nil {
		gateway.WriteError(w, http.StatusBadGateway, "the Redmine answered something that is not a wiki page: "+err.Error())
		return
	}
	r.serveAttachment(w, req, answer.WikiPage.Attachments)
}

func (r *relay) fetched(w http.ResponseWriter, status int, err error) bool {
	if err != nil {
		gateway.WriteError(w, http.StatusBadGateway, "the Redmine could not be reached: "+err.Error())
		return false
	}
	if status != http.StatusOK {
		gateway.WriteError(w, status, fmt.Sprintf("the Redmine answered %d", status))
		return false
	}
	return true
}

// serveAttachment downloads the attachment the issue or page lists and
// answers with its text, filtered: a text attachment as it is, a PDF or an
// image as the text extracted on the host. Nothing else passes, and the
// file itself never does. Errors name the attachment by id, since its file
// name has not been through the filter.
func (r *relay) serveAttachment(w http.ResponseWriter, req *http.Request, listed []attachment) {
	aid := req.PathValue("aid")
	var found *attachment
	for i := range listed {
		if strconv.Itoa(listed[i].ID) == aid {
			found = &listed[i]
		}
	}
	if found == nil {
		gateway.WriteError(w, http.StatusNotFound, fmt.Sprintf("attachment %s is not listed there", aid))
		return
	}
	isPDF := found.ContentType == "application/pdf"
	isText := strings.HasPrefix(found.ContentType, "text/") || found.ContentType == "application/json"
	if !isPDF && !isText && !redact.IsImage(found.ContentType) {
		gateway.WriteError(w, http.StatusUnsupportedMediaType, fmt.Sprintf("attachment %s is %s; only text, PDF and image attachments pass the filter", aid, found.ContentType))
		return
	}
	content, err := r.api.download(found.ContentURL, maxAttachment)
	if err != nil {
		gateway.WriteError(w, http.StatusBadGateway, fmt.Sprintf("download attachment %s: %s", aid, err))
		return
	}
	var text string
	if isText {
		if text, err = redact.DecodeText(content); err != nil {
			gateway.WriteError(w, http.StatusUnsupportedMediaType, fmt.Sprintf("attachment %s: %s", aid, err))
			return
		}
	} else if text, err = redact.ExtractText(content, isPDF); err != nil {
		gateway.WriteError(w, http.StatusBadGateway, fmt.Sprintf("read the text of attachment %s: %s", aid, err))
		return
	}
	r.answer(w, req, func(hidden []string) (review.Rendered, error) {
		filtered, marks := r.filter.TextHiding(text, hidden)
		return review.Rendered{ContentType: "text/plain; charset=utf-8", Content: filtered, Marks: marks, Display: filtered}, nil
	})
}
