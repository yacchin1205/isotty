package dir

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/yazawa/isotty/internal/isotty/host/gateway"
	"github.com/yazawa/isotty/internal/isotty/host/redact"
	"github.com/yazawa/isotty/internal/isotty/host/review"
)

// maxFile bounds what is read of one file, as of one attachment of a mail
// or an issue.
const maxFile = 50 << 20

// reviewWait is how long a read waits for the human's review before the VM
// is told to ask for it; the same read again finds the decision.
var reviewWait = review.Life

// Delivery is what the relay handed the VM, or was kept from it, for the
// audit record.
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
	Marks    []redact.Mark
}

type relay struct {
	pins    ProjectConfig
	reviews *review.Queue
	filter  *redact.Filter
	record  func(Delivery) error
}

// Handler serves the VM's reads of the directories pinned for the project.
func Handler(pins ProjectConfig, gitleaksConfig string, reviews *review.Queue, record func(Delivery) error) (http.Handler, error) {
	filter, err := redact.NewFilter(gitleaksConfig)
	if err != nil {
		return nil, err
	}
	r := &relay{pins: pins, reviews: reviews, filter: filter, record: record}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /status", r.status)
	mux.HandleFunc("GET /{name}/list", r.list)
	mux.HandleFunc("GET /{name}/file", r.file)
	return mux, nil
}

// answer hands the VM the answer to its read as review.Answer does,
// recorded as a delivery of this relay; approved tells of an answer that
// waits for no review whatever the project says.
func (r *relay) answer(w http.ResponseWriter, req *http.Request, approved bool, render review.Render) {
	target := req.URL.RequestURI()
	r.reviews.Answer(w, req, approved, reviewWait, render,
		func(rendered review.Rendered, how review.Passed) error {
			return r.record(Delivery{Reviewed: how.Reviewed, Reviewer: how.Reviewer, Score: how.Score, Target: target, Content: rendered.Content, Marks: rendered.Marks})
		},
		func() error { return r.record(Delivery{Withheld: true, Target: target}) })
}

// status names the directories, not where they are on the host, and
// whether reads wait for the human: it holds nothing of their contents.
func (r *relay) status(w http.ResponseWriter, req *http.Request) {
	names := make([]string, len(r.pins.Dirs))
	for i, d := range r.pins.Dirs {
		names[i] = d.Name
	}
	r.answer(w, req, true, func([]string) (review.Rendered, error) {
		body, err := json.Marshal(map[string]any{"dirs": names, "review": !r.pins.Approve})
		if err != nil {
			return review.Rendered{}, err
		}
		return review.Rendered{ContentType: "application/json", Content: string(body)}, nil
	})
}

// resolve returns the place on the host of the path the VM asks for in the
// named directory, which must lie in it once every link is followed: a
// link that leads out of the directory is not followed for the VM.
func (r *relay) resolve(w http.ResponseWriter, req *http.Request) (string, string, bool) {
	name := req.PathValue("name")
	d, ok := r.pins.Find(name)
	if !ok {
		gateway.WriteError(w, http.StatusForbidden, fmt.Sprintf("%s is not among the directories named for this VM; ask the human to run `isotty host dir add %s <path>` on the host if it should be", name, name))
		return "", "", false
	}
	root, err := filepath.EvalSymlinks(d.Path)
	if err != nil {
		gateway.WriteError(w, http.StatusBadGateway, fmt.Sprintf("the directory %s is not there on the host: %s", name, pathError(err)))
		return "", "", false
	}
	// Cleaned as a path from the root, so that .. cannot climb out of it.
	rel := strings.TrimPrefix(filepath.Clean("/"+req.URL.Query().Get("path")), "/")
	place, err := filepath.EvalSymlinks(filepath.Join(root, rel))
	if err != nil {
		status := http.StatusBadGateway
		if os.IsNotExist(err) {
			status = http.StatusNotFound
		}
		gateway.WriteError(w, status, fmt.Sprintf("%s in %s: %s", shown(rel), name, pathError(err)))
		return "", "", false
	}
	if place != root && !strings.HasPrefix(place, root+string(filepath.Separator)) {
		gateway.WriteError(w, http.StatusForbidden, fmt.Sprintf("%s in %s leads out of the directory, by a link; only what lies in it is read", shown(rel), name))
		return "", "", false
	}
	return place, rel, true
}

func shown(rel string) string {
	if rel == "" {
		return "."
	}
	return rel
}

// pathError is the error without the host's path, which the VM is not told.
func pathError(err error) string {
	var pathErr *os.PathError
	if errors.As(err, &pathErr) {
		return pathErr.Err.Error()
	}
	return err.Error()
}

type entry struct {
	Name string `json:"name"`
	// Type is dir, file, or link for a link whatever it leads to.
	Type string `json:"type"`
	Size int64  `json:"size"`
}

// list answers with the names in a directory. A name can hold what the
// filter hides, so each goes through it; one it changed cannot be read by
// the name the VM gets.
func (r *relay) list(w http.ResponseWriter, req *http.Request) {
	place, rel, ok := r.resolve(w, req)
	if !ok {
		return
	}
	found, err := os.ReadDir(place)
	if err != nil {
		gateway.WriteError(w, http.StatusBadRequest, fmt.Sprintf("%s in %s: %s", shown(rel), req.PathValue("name"), pathError(err)))
		return
	}
	entries := make([]entry, len(found))
	for i, f := range found {
		info, err := f.Info()
		if err != nil {
			gateway.WriteError(w, http.StatusBadGateway, fmt.Sprintf("%s in %s: %s", shown(rel), req.PathValue("name"), pathError(err)))
			return
		}
		entries[i] = entry{Name: f.Name(), Type: "file", Size: info.Size()}
		switch {
		case f.Type()&os.ModeSymlink != 0:
			entries[i].Type = "link"
		case f.IsDir():
			entries[i].Type = "dir"
		}
	}
	r.answer(w, req, r.pins.Approve, func(hidden []string) (review.Rendered, error) {
		filtered := make([]entry, len(entries))
		var marks []redact.Mark
		var display strings.Builder
		for i, e := range entries {
			name, found := r.filter.TextHiding(e.Name, hidden)
			for _, m := range found {
				m.Field = fmt.Sprintf("entries[%d].name", i)
				marks = append(marks, m)
			}
			filtered[i] = entry{Name: name, Type: e.Type, Size: e.Size}
			fmt.Fprintf(&display, "%-4s %10d  %s\n", e.Type, e.Size, name)
		}
		body, err := json.Marshal(map[string]any{"path": shown(rel), "entries": filtered})
		if err != nil {
			return review.Rendered{}, err
		}
		return review.Rendered{ContentType: "application/json", Content: string(body), Marks: marks, Display: display.String()}, nil
	})
}

// file answers with a file's text, filtered: a text file as it is, a PDF
// or an image as the text read from it on the host, so that the file
// itself never reaches the VM. What a file is, is told from its content.
func (r *relay) file(w http.ResponseWriter, req *http.Request) {
	place, rel, ok := r.resolve(w, req)
	if !ok {
		return
	}
	name := req.PathValue("name")
	f, err := os.Open(place)
	if err != nil {
		gateway.WriteError(w, http.StatusBadGateway, fmt.Sprintf("%s in %s: %s", shown(rel), name, pathError(err)))
		return
	}
	defer f.Close()
	content, err := io.ReadAll(io.LimitReader(f, maxFile+1))
	if err != nil {
		// A directory, among others.
		gateway.WriteError(w, http.StatusBadRequest, fmt.Sprintf("%s in %s: %s", shown(rel), name, pathError(err)))
		return
	}
	if len(content) > maxFile {
		gateway.WriteError(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("%s in %s is larger than %d MB, the most that is read of a file", shown(rel), name, maxFile>>20))
		return
	}
	isPDF := bytes.HasPrefix(content, []byte("%PDF-"))
	var text string
	if isPDF || redact.IsImage(http.DetectContentType(content)) {
		if text, err = redact.ExtractText(content, isPDF); err != nil {
			gateway.WriteError(w, http.StatusBadGateway, fmt.Sprintf("read the text of %s in %s: %s", shown(rel), name, err))
			return
		}
	} else if text, err = redact.DecodeText(content); err != nil {
		gateway.WriteError(w, http.StatusUnsupportedMediaType, fmt.Sprintf("%s in %s: %s; only text, PDF and image files pass the filter", shown(rel), name, err))
		return
	}
	r.answer(w, req, r.pins.Approve, func(hidden []string) (review.Rendered, error) {
		filtered, marks := r.filter.TextHiding(text, hidden)
		return review.Rendered{ContentType: "text/plain; charset=utf-8", Content: filtered, Marks: marks, Display: filtered}, nil
	})
}
