package isotty

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"sigs.k8s.io/yaml"
)

// defaultIdleStop is how long a VM stays up without agent work by default:
// long enough for a human to read what an agent did and answer it.
const defaultIdleStop = 30 * time.Minute

// defaultIdleNotice is how long before the power-off the agents are told
// of it by default: long enough to leave word of what waits.
const defaultIdleNotice = 5 * time.Minute

// IdleConfig is the host's own choice of when a VM without agent work
// powers off, ~/.isotty/idle.yaml. It is never synced: what the VM may cost
// is the human's to decide, not the agent's.
type IdleConfig struct {
	// StopAfter unset is the default; 0 never stops.
	StopAfter *idleDuration `json:"stop_after,omitempty"`
	// NoticeBefore unset is the default; 0 tells the agents nothing.
	NoticeBefore *idleDuration `json:"notice_before,omitempty"`
}

func IdleConfigPath(homeDir string) string {
	return filepath.Join(homeDir, "idle.yaml")
}

// LoadIdleConfig returns the defaults when the file does not exist.
func LoadIdleConfig(homeDir string) (IdleConfig, error) {
	path := IdleConfigPath(homeDir)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return IdleConfig{}, nil
		}
		return IdleConfig{}, fmt.Errorf("read %s: %w", path, err)
	}
	var cfg IdleConfig
	if err := yaml.UnmarshalStrict(data, &cfg); err != nil {
		return IdleConfig{}, fmt.Errorf("parse %s: %w", path, err)
	}
	if cfg.Stop() != 0 && cfg.Notice() >= cfg.Stop() {
		return IdleConfig{}, fmt.Errorf("%s: notice_before (%s) is not shorter than stop_after (%s), so the agents would be told before the VM had been without work", path, cfg.Notice(), cfg.Stop())
	}
	return cfg, nil
}

func (c IdleConfig) Stop() time.Duration {
	if c.StopAfter == nil {
		return defaultIdleStop
	}
	return time.Duration(*c.StopAfter)
}

// Notice is how long before the power-off the agents are told of it.
func (c IdleConfig) Notice() time.Duration {
	if c.NoticeBefore == nil {
		return defaultIdleNotice
	}
	return time.Duration(*c.NoticeBefore)
}

// idleDuration is a duration as Go writes one, "30m" or "2h"; a bare 0
// turns what it times off.
type idleDuration time.Duration

func (d *idleDuration) UnmarshalJSON(data []byte) error {
	if bytes.Equal(data, []byte("0")) {
		*d = 0
		return nil
	}
	var text string
	if err := json.Unmarshal(data, &text); err != nil {
		return fmt.Errorf("a duration such as 30m, or 0 for never, is expected: %s", data)
	}
	parsed, err := time.ParseDuration(text)
	if err != nil {
		return err
	}
	if parsed < 0 {
		return fmt.Errorf("the duration is negative: %s", text)
	}
	*d = idleDuration(parsed)
	return nil
}
