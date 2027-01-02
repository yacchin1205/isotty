// Package dok runs tasks on the GPUs of Sakura's Koukaryoku DOK for the
// agent, with the host's API key, within what the human agreed to: which
// plans, how many at once, for how long. A task runs one command in a
// container and ends; what it needs goes in by a URL that expires, and
// what it leaves comes back as its output and its artifact. See
// docs/CHILD.md.
package dok

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"sigs.k8s.io/yaml"
)

// MinTimeLimit is the least time limit DOK takes for a task.
const MinTimeLimit = 10 * time.Minute

// MaxInput bounds what a task is handed from the VM, which travels to the
// host as one request. What is larger, model weights say, the container
// fetches itself.
const MaxInput = 32 << 20

var (
	planPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
	// The name is part of a tag, and shared with the child VMs.
	namePattern  = regexp.MustCompile(`^[a-z]([a-z0-9-]{0,18}[a-z0-9])?$`)
	imagePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/:@-]*$`)
)

// Tasks is the agreement on DOK tasks, a part of the project's setting of
// its children: which plans a task may use, how many tasks may wait or
// run at once, and how long one may run at most. It is there for what the
// GPUs cost; what runs in a task is the agent's business.
type Tasks struct {
	Max          int      `json:"max"`
	Plans        []string `json:"plans"`
	MaxTimeLimit string   `json:"max_time_limit"`
}

func (c Tasks) Validate() error {
	if c.Max < 1 {
		return errors.New("max must be at least 1")
	}
	if len(c.Plans) == 0 {
		return errors.New("plans must name at least one plan")
	}
	for _, plan := range c.Plans {
		if !planPattern.MatchString(plan) {
			return fmt.Errorf("invalid plan %q", plan)
		}
	}
	limit, err := time.ParseDuration(c.MaxTimeLimit)
	if err != nil {
		return fmt.Errorf("max_time_limit: %w", err)
	}
	if limit < MinTimeLimit {
		return fmt.Errorf("max_time_limit %s is under the %s DOK takes at least", c.MaxTimeLimit, MinTimeLimit)
	}
	return nil
}

// TimeLimit is the longest a task may run.
func (c Tasks) TimeLimit() time.Duration {
	limit, err := time.ParseDuration(c.MaxTimeLimit)
	if err != nil {
		panic(err) // Validate has read it.
	}
	return limit
}

// Canonical puts the plans in order.
func (c Tasks) Canonical() Tasks {
	c.Plans = slices.Sorted(slices.Values(c.Plans))
	return c
}

// Summary is the agreement in one line.
func (c Tasks) Summary() string {
	s := c.Canonical()
	return fmt.Sprintf("DOK tasks: max %d, plans %s, time limit up to %s", s.Max, strings.Join(s.Plans, ","), s.MaxTimeLimit)
}

// Request is what the VM asks for; the relay checks it against the
// agreement before any credential is used.
type Request struct {
	Name    string   `json:"name"`
	Plan    string   `json:"plan"`
	Image   string   `json:"image"`
	Command []string `json:"command"`
	// TimeLimit is in seconds; 0 asks for the longest the agreement allows.
	TimeLimit int `json:"time_limit"`
	// Input is a gzipped tar of what the command finds in the directory
	// it starts in; nil for none.
	Input []byte `json:"input"`
}

// Allows checks a request against the agreement, `live` being the number
// of the parent's tasks that wait or run.
func (c Tasks) Allows(req Request, live int) error {
	if !namePattern.MatchString(req.Name) {
		return fmt.Errorf("invalid name %q: lower-case letters, digits and dashes, 20 characters at most", req.Name)
	}
	if live >= c.Max {
		return fmt.Errorf("this project may have %d DOK task(s) waiting or running and has %d; wait for one to end, or delete one", c.Max, live)
	}
	if !slices.Contains(c.Plans, req.Plan) {
		return fmt.Errorf("plan %s is not one this project may use: %s", req.Plan, strings.Join(c.Plans, ", "))
	}
	if !imagePattern.MatchString(req.Image) {
		return fmt.Errorf("invalid image %q", req.Image)
	}
	if len(req.Command) == 0 {
		return errors.New("a task needs a command to run")
	}
	// Held against the agreement as seconds: a number of them too large
	// for a duration would come out as another.
	if req.TimeLimit > int(c.TimeLimit().Seconds()) {
		return fmt.Errorf("time limit of %d seconds is over the %s this project may use", req.TimeLimit, c.MaxTimeLimit)
	}
	limit := time.Duration(req.TimeLimit) * time.Second
	if limit < MinTimeLimit {
		return fmt.Errorf("time limit %s is under the %s DOK takes at least", limit, MinTimeLimit)
	}
	if len(req.Input) > MaxInput {
		return fmt.Errorf("the input is %d bytes, over the %d a task is handed; have the container fetch what is larger", len(req.Input), MaxInput)
	}
	return nil
}

// HostConfig is the host's own: the API key that runs the tasks, and the
// bucket a task's input waits in with the key that may read and write it.
// ~/.isotty/dok.yaml, which `isotty host children login` writes; it is
// never synced.
type HostConfig struct {
	// Zone is the zone of Sakura Cloud the tasks run in, is1a say.
	Zone              string `json:"zone"`
	AccessToken       string `json:"access_token"`
	AccessTokenSecret string `json:"access_token_secret"`
	// Endpoint and Region are the object storage site's, such as
	// s3.isk01.sakurastorage.jp and jp-north-1.
	Endpoint        string `json:"endpoint"`
	Region          string `json:"region"`
	Bucket          string `json:"bucket"`
	AccessKeyID     string `json:"access_key_id"`
	SecretAccessKey string `json:"secret_access_key"`
}

func HostConfigPath(homeDir string) string {
	return filepath.Join(homeDir, "dok.yaml")
}

func LoadHostConfig(homeDir string) (HostConfig, error) {
	path := HostConfigPath(homeDir)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return HostConfig{}, fmt.Errorf("%s does not exist; run `isotty host children login --dok-bucket <bucket>` on this host", path)
		}
		return HostConfig{}, fmt.Errorf("read %s: %w", path, err)
	}
	var cfg HostConfig
	if err := yaml.UnmarshalStrict(data, &cfg); err != nil {
		return HostConfig{}, fmt.Errorf("parse %s: %w", path, err)
	}
	for _, field := range []struct{ key, value string }{
		{"zone", cfg.Zone}, {"access_token", cfg.AccessToken}, {"access_token_secret", cfg.AccessTokenSecret},
		{"endpoint", cfg.Endpoint}, {"region", cfg.Region}, {"bucket", cfg.Bucket},
		{"access_key_id", cfg.AccessKeyID}, {"secret_access_key", cfg.SecretAccessKey},
	} {
		if strings.TrimSpace(field.value) == "" {
			return HostConfig{}, fmt.Errorf("%s does not define %s", path, field.key)
		}
	}
	return cfg, nil
}

// SaveHostConfig keeps the keys where the host's user alone reads them.
func SaveHostConfig(homeDir string, cfg HostConfig) error {
	data, err := yaml.Marshal(cfg)
	if err != nil {
		return err
	}
	path := HostConfigPath(homeDir)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o600)
}

// Check tells whether the keys do what the relay will ask of them: DOK
// answers the API key about tasks, and the bucket takes a file and gives
// it up.
func Check(cfg HostConfig) error {
	if _, err := NewClient(cfg).List("isotty-login"); err != nil {
		return err
	}
	store := NewStorage(cfg)
	if err := store.Put("isotty/login", []byte("isotty host children login\n")); err != nil {
		return err
	}
	return store.Delete("isotty/login")
}
