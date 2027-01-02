package isotty

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"sigs.k8s.io/yaml"
)

// How long a login lasts by default: what a Google Workspace allows a
// session at most, and what `aws login` does.
const (
	defaultGcloudLogin = 24 * time.Hour
	defaultAWSLogin    = 12 * time.Hour
)

// LoginConfig is how long the human's logins on the host last,
// ~/.isotty/login.yaml. Neither gcloud nor AWS tells when a login ends,
// and the length is an administrator's setting that differs from one
// organization to the next, so the human says it.
type LoginConfig struct {
	// Unset is the default; 0 is a login that does not end, of which
	// nothing is told.
	Gcloud *idleDuration `json:"gcloud,omitempty"`
	AWS    *idleDuration `json:"aws,omitempty"`
}

func LoginConfigPath(homeDir string) string {
	return filepath.Join(homeDir, "login.yaml")
}

// LoadLoginConfig returns the defaults when the file does not exist.
func LoadLoginConfig(homeDir string) (LoginConfig, error) {
	path := LoginConfigPath(homeDir)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return LoginConfig{}, nil
		}
		return LoginConfig{}, fmt.Errorf("read %s: %w", path, err)
	}
	var cfg LoginConfig
	if err := yaml.UnmarshalStrict(data, &cfg); err != nil {
		return LoginConfig{}, fmt.Errorf("parse %s: %w", path, err)
	}
	return cfg, nil
}

func (c LoginConfig) GcloudLasts() time.Duration {
	if c.Gcloud == nil {
		return defaultGcloudLogin
	}
	return time.Duration(*c.Gcloud)
}

func (c LoginConfig) AWSLasts() time.Duration {
	if c.AWS == nil {
		return defaultAWSLogin
	}
	return time.Duration(*c.AWS)
}
