package dok

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// The states DOK gives a task. One that waits for a GPU or runs is live:
// it holds, or will hold, a GPU.
const (
	StatusWaiting = "waiting"
	StatusRunning = "running"
)

// Task is a task as DOK tells of it.
type Task struct {
	ID           string      `json:"id"`
	Name         string      `json:"name"`
	Status       string      `json:"status"`
	Tags         []string    `json:"tags"`
	CreatedAt    string      `json:"created_at"`
	ErrorMessage string      `json:"error_message"`
	Containers   []Container `json:"containers"`
	Artifact     *Artifact   `json:"artifact"`
}

type Container struct {
	Image            string `json:"image"`
	Plan             string `json:"plan"`
	ExitCode         *int   `json:"exit_code"`
	ExecutionSeconds *int   `json:"execution_seconds"`
}

type Artifact struct {
	ID        string `json:"id"`
	SizeBytes int64  `json:"size_bytes"`
}

// Live is true while the task holds, or waits for, a GPU.
func (t Task) Live() bool {
	return t.Status == StatusWaiting || t.Status == StatusRunning
}

// TaskSpec is a task to create.
type TaskSpec struct {
	Name        string
	Tags        []string
	Image       string
	Plan        string
	Entrypoint  []string
	Command     []string
	Environment map[string]string
	TimeLimit   time.Duration
}

// API is what the relay needs from DOK; Client provides it, tests fake it.
type API interface {
	Create(spec TaskSpec) (Task, error)
	// List returns the tasks that carry every one of the tags.
	List(tags ...string) ([]Task, error)
	Cancel(id string) error
	// Delete removes the record of a task that has ended.
	Delete(id string) error
	// Output opens what the task wrote to its standard output and error;
	// found is false for a task that never ran.
	Output(id string) (body io.ReadCloser, found bool, err error)
	// Artifact opens the gzipped tar of what the task left in its
	// artifact directory.
	Artifact(artifactID string) (io.ReadCloser, error)
}

// Client speaks DOK's API with the host's API key.
type Client struct {
	base          string
	token, secret string
	http          *http.Client
}

func NewClient(cfg HostConfig) *Client {
	return &Client{
		base:  "https://secure.sakura.ad.jp/cloud/zone/" + url.PathEscape(cfg.Zone) + "/api/managed-container/1.0",
		token: cfg.AccessToken, secret: cfg.AccessTokenSecret,
		http: &http.Client{Timeout: time.Minute},
	}
}

// call sends one request and decodes the answer into out when the status
// is the one wanted.
func (c *Client) call(method, path string, body any, want int, out any) error {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequest(method, c.base+path, reader)
	if err != nil {
		return err
	}
	req.SetBasicAuth(c.token, c.secret)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("DOK: %w", err)
	}
	defer resp.Body.Close()
	answer, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return fmt.Errorf("DOK: %w", err)
	}
	if resp.StatusCode != want {
		return &StatusError{Status: resp.StatusCode, Message: fmt.Sprintf("DOK: %s %s: %s %s", method, path, resp.Status, strings.TrimSpace(string(answer)))}
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(answer, out); err != nil {
		return fmt.Errorf("DOK: %s %s: %w", method, path, err)
	}
	return nil
}

// StatusError is an answer of DOK's other than the one wanted.
type StatusError struct {
	Status  int
	Message string
}

func (e *StatusError) Error() string { return e.Message }

func (c *Client) Create(spec TaskSpec) (Task, error) {
	container := map[string]any{"image": spec.Image, "plan": spec.Plan, "entrypoint": spec.Entrypoint, "command": spec.Command}
	// DOK refuses an environment that is null, and takes a task without one.
	if spec.Environment != nil {
		container["environment"] = spec.Environment
	}
	var task Task
	err := c.call(http.MethodPost, "/tasks/", map[string]any{
		"name": spec.Name,
		"tags": spec.Tags,
		// Without one DOK lets a task run for twenty days.
		"execution_time_limit_sec": int(spec.TimeLimit.Seconds()),
		"containers":               []map[string]any{container},
	}, http.StatusCreated, &task)
	return task, err
}

func (c *Client) List(tags ...string) ([]Task, error) {
	var tasks []Task
	for page := 1; ; page++ {
		query := url.Values{"tag": tags, "page_size": {"100"}, "page": {fmt.Sprint(page)}}
		var answer struct {
			Meta struct {
				TotalPages int `json:"total_pages"`
			} `json:"meta"`
			Results []Task `json:"results"`
		}
		if err := c.call(http.MethodGet, "/tasks/?"+query.Encode(), nil, http.StatusOK, &answer); err != nil {
			return nil, err
		}
		tasks = append(tasks, answer.Results...)
		if page >= answer.Meta.TotalPages {
			return tasks, nil
		}
	}
}

func (c *Client) Cancel(id string) error {
	return c.call(http.MethodPost, "/tasks/"+url.PathEscape(id)+"/cancel/", nil, http.StatusOK, nil)
}

func (c *Client) Delete(id string) error {
	return c.call(http.MethodDelete, "/tasks/"+url.PathEscape(id)+"/", nil, http.StatusNoContent, nil)
}

// download asks DOK where a file is and opens it there.
func (c *Client) download(path string) (io.ReadCloser, error) {
	var where struct {
		URL string `json:"url"`
	}
	if err := c.call(http.MethodGet, path, nil, http.StatusOK, &where); err != nil {
		return nil, err
	}
	// The file may be gigabytes: no deadline for the whole of it.
	resp, err := (&http.Client{}).Get(where.URL)
	if err != nil {
		return nil, fmt.Errorf("DOK: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("DOK: the file of %s: %s", path, resp.Status)
	}
	return resp.Body, nil
}

func (c *Client) Output(id string) (io.ReadCloser, bool, error) {
	body, err := c.download("/tasks/" + url.PathEscape(id) + "/download/output/")
	var status *StatusError
	if errors.As(err, &status) && status.Status == http.StatusNotFound {
		return nil, false, nil
	}
	return body, err == nil, err
}

func (c *Client) Artifact(artifactID string) (io.ReadCloser, error) {
	return c.download("/artifacts/" + url.PathEscape(artifactID) + "/download/")
}
