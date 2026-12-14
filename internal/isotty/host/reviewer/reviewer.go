// Package reviewer has a model the human runs on the host look at an
// answer that waits for their review, and lets it pass when the model's
// score is under the threshold the human gave. See docs/REVIEW.md.
package reviewer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"sigs.k8s.io/yaml"
)

// LocalJev is local-jev (https://github.com/amithgc/local-jev) run by the
// human on this host.
const LocalJev = "local-jev"

// Known lists the reviewers isotty can ask.
var Known = []string{LocalJev}

// Reviewer is one reviewer as the human set it up: where it listens,
// which model answers, and from which score on they look themselves. The
// model and the threshold are theirs to give: at a threshold of 0 it
// passes nothing, at 1 nearly everything.
type Reviewer struct {
	Name      string   `json:"name"`
	URL       string   `json:"url"`
	Model     string   `json:"model"`
	Threshold *float64 `json:"threshold"`
	// Timeout is how long one answer may take, as time.ParseDuration
	// reads it; past it the answer waits for the human.
	Timeout string `json:"timeout"`
}

// DefaultTimeout is the Timeout of a reviewer set up without one.
const DefaultTimeout = "30s"

func (r Reviewer) timeout() (time.Duration, error) {
	d, err := time.ParseDuration(r.Timeout)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("the timeout of %s is %q, which is not a time such as 30s", r.Name, r.Timeout)
	}
	return d, nil
}

// Config names the reviewers of this host, for every project.
type Config struct {
	Reviewers []Reviewer `json:"reviewers,omitempty"`
}

func ConfigPath(homeDir string) string {
	return filepath.Join(homeDir, "reviewers.yaml")
}

// Load returns the host's reviewers, none when the file is not there.
func Load(homeDir string) (Config, error) {
	path := ConfigPath(homeDir)
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return Config{}, nil
	}
	if err != nil {
		return Config{}, fmt.Errorf("read %s: %w", path, err)
	}
	var cfg Config
	if err := yaml.UnmarshalStrict(data, &cfg); err != nil {
		return Config{}, fmt.Errorf("parse %s: %w", path, err)
	}
	for _, r := range cfg.Reviewers {
		if err := r.Validate(); err != nil {
			return Config{}, fmt.Errorf("%s: %w", path, err)
		}
	}
	return cfg, nil
}

func (r Reviewer) Validate() error {
	if !slices.Contains(Known, r.Name) {
		return fmt.Errorf("unknown reviewer %q; isotty knows %s", r.Name, strings.Join(Known, ", "))
	}
	if u, err := url.Parse(r.URL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("the reviewer %s is asked at %q, which is not an http(s) URL", r.Name, r.URL)
	}
	if strings.TrimSpace(r.Model) == "" {
		return fmt.Errorf("the reviewer %s names no model", r.Name)
	}
	if _, err := r.timeout(); err != nil {
		return err
	}
	if r.Threshold == nil {
		return fmt.Errorf("the reviewer %s has no threshold", r.Name)
	}
	if *r.Threshold < 0 || *r.Threshold > 1 {
		return fmt.Errorf("the threshold of %s is %v; a score is from 0 to 1", r.Name, *r.Threshold)
	}
	return nil
}

// Save writes the host's reviewers; none removes the file.
func Save(homeDir string, cfg Config) error {
	path := ConfigPath(homeDir)
	if len(cfg.Reviewers) == 0 {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("remove %s: %w", path, err)
		}
		return nil
	}
	data, err := yaml.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("marshal the reviewers: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create %s: %w", filepath.Dir(path), err)
	}
	return os.WriteFile(path, data, 0o600)
}

// Verdict is what a reviewer made of an answer.
type Verdict struct {
	// Reviewer is empty when the host has none.
	Reviewer string
	// Score is how likely the reviewer holds that something personal is
	// left, and Took how long it needed to say so.
	Score float64
	Took  time.Duration
	// Pass: the answer may go to the VM without the human.
	Pass bool
}

// pseudonym finds the names the filter gave people. The reviewer sees
// "..." in their place: they stand where people's names stood, and in
// what was measured a model scored a real name among them lower. They are
// not simply cut out, as the text around a cut joins into words that were
// never there.
var pseudonym = regexp.MustCompile(`Person-[0-9a-f]{6}|\bMe\b`)

// Screen asks the host's reviewers about the answer as the human would
// read it, but for the pseudonyms. It
// passes only when every reviewer scores under its threshold; the verdict
// is that of the reviewer that decided.
func Screen(ctx context.Context, homeDir, text string) (Verdict, error) {
	cfg, err := Load(homeDir)
	if err != nil {
		return Verdict{}, err
	}
	text = pseudonym.ReplaceAllString(text, "...")
	var verdict Verdict
	for _, r := range cfg.Reviewers {
		score, took, err := localJevAsk(ctx, r, text)
		if err != nil {
			return Verdict{Reviewer: r.Name}, err
		}
		verdict = Verdict{Reviewer: r.Name, Score: score, Took: took, Pass: score < *r.Threshold}
		if !verdict.Pass {
			return verdict, nil
		}
	}
	return verdict, nil
}

// Note says, for the human who gets the answer, what the reviewer made of
// it.
func Note(verdict Verdict, err error) string {
	switch {
	case err != nil && verdict.Reviewer == "":
		return fmt.Sprintf("the host's reviewers could not be asked: %v", err)
	case err != nil:
		return fmt.Sprintf("%s could not judge: %v", verdict.Reviewer, err)
	case verdict.Reviewer == "":
		return ""
	default:
		return fmt.Sprintf("%s %.2f in %s", verdict.Reviewer, verdict.Score, verdict.Took.Round(time.Second))
	}
}

// Check asks the reviewer one question with the model, and tells what it
// scored and how long it took, which on a host too small for the model is
// long.
func Check(ctx context.Context, r Reviewer) (float64, time.Duration, error) {
	if err := r.Validate(); err != nil {
		return 0, 0, err
	}
	return localJevAsk(ctx, r, "The meeting moved to 3 pm.")
}

// Alive tells whether the reviewer is up, without asking it a question,
// which takes it the time of a judgement.
func Alive(r Reviewer) error {
	timeout, err := r.timeout()
	if err != nil {
		return err
	}
	client := &http.Client{Timeout: timeout}
	resp, err := client.Get(r.URL + "/healthz")
	if err != nil {
		return fmt.Errorf("local-jev does not answer at %s: %w", r.URL, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("local-jev answered %d at %s/healthz", resp.StatusCode, r.URL)
	}
	return nil
}

// Guide tells how to make the reviewer answer with the model.
func Guide(r Reviewer) string {
	return `Run local-jev on this host, with the model you named:

  git clone https://github.com/amithgc/local-jev && cd local-jev
  uv venv --python 3.12 .venv && uv pip install --python .venv/bin/python -e .
  .venv/bin/local-jev serve --model ` + r.Model + `

Its first start downloads the model and answers nothing until it has.
Which model suits this machine, in memory and speed, is in local-jev's
README; ` + "`local-jev models`" + ` lists them. isotty asks it at
` + r.URL + ` and does not start it: keep it running while the VM
reads.

`
}

// LocalJevURL is where local-jev listens unless started with --host or
// --port.
const LocalJevURL = "http://127.0.0.1:8765"

// localJevQuestion is in English also for text in Japanese: in the one
// comparison made, a model told such text apart better with it than with
// the same question in Japanese.
const localJevQuestion = "Apart from placeholders such as [name], [email], [phone], [secret], [ip], [domain] and [hidden], the text still contains a real person's name, e-mail address, phone number or other contact detail."

func localJevAsk(ctx context.Context, r Reviewer, state string) (float64, time.Duration, error) {
	timeout, err := r.timeout()
	if err != nil {
		return 0, 0, err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	model := r.Model
	body, err := json.Marshal(map[string]any{
		"model": model,
		"state": state,
		"questions": map[string]any{
			"personal": map[string]string{"type": "noul", "instructions": localJevQuestion},
		},
	})
	if err != nil {
		return 0, 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.URL+"/v1/systemone", bytes.NewReader(body))
	if err != nil {
		return 0, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	start := time.Now()
	resp, err := http.DefaultClient.Do(req)
	if errors.Is(err, context.DeadlineExceeded) {
		return 0, 0, fmt.Errorf("local-jev did not answer within %s", timeout)
	}
	if err != nil {
		return 0, 0, fmt.Errorf("local-jev does not answer at %s: %w", r.URL, err)
	}
	defer resp.Body.Close()
	answer, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if errors.Is(err, context.DeadlineExceeded) {
		return 0, 0, fmt.Errorf("local-jev did not answer within %s", timeout)
	}
	if err != nil {
		return 0, 0, fmt.Errorf("read local-jev's answer: %w", err)
	}
	took := time.Since(start)
	if resp.StatusCode != http.StatusOK {
		return 0, 0, fmt.Errorf("local-jev answered %d: %s", resp.StatusCode, strings.TrimSpace(string(answer)))
	}
	// local-jev keeps only the start and end of a text longer than the
	// model's window, and says so here.
	if resp.Header.Get("x-local-jev-truncated") == "true" {
		return 0, 0, errors.New("local-jev cut the text short, so it did not see all of it")
	}
	var out struct {
		Model   string `json:"model"`
		Answers map[string]struct {
			Noul *float64 `json:"noul"`
		} `json:"answers"`
	}
	if err := json.Unmarshal(answer, &out); err != nil {
		return 0, 0, fmt.Errorf("parse local-jev's answer: %w", err)
	}
	if out.Model != model {
		return 0, 0, fmt.Errorf("local-jev answered with the model %q, not %s", out.Model, model)
	}
	personal, ok := out.Answers["personal"]
	if !ok || personal.Noul == nil {
		return 0, 0, errors.New("local-jev's answer lacks the score")
	}
	return *personal.Noul, took, nil
}
