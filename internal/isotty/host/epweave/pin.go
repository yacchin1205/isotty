package epweave

import (
	"fmt"
	"strings"

	"github.com/yazawa/isotty/internal/isotty/host/pin"
)

// PinKind names the host pin of the project config; see package pin.
const PinKind = "epweave"

// VerifyPinned returns the synced config only when it matches the host pin.
func VerifyPinned(homeDir, projectHash string, synced ProjectConfig) (ProjectConfig, error) {
	pinned, ok, err := LoadPin(homeDir, projectHash)
	if err != nil {
		return ProjectConfig{}, err
	}
	if !ok {
		return ProjectConfig{}, fmt.Errorf("ep_weave is configured in .isotty/epweave.yaml but not pinned on this host; run `isotty host epweave add%s` here to accept it", prefixFlags(synced.Prefixes))
	}
	if !pinned.SamePrefixes(synced) {
		return ProjectConfig{}, fmt.Errorf(
			".isotty/epweave.yaml (prefixes %s) differs from the prefixes pinned on this host (%s); the file is synced from the VM, so something in the VM may have edited it. Review it, then run `isotty host epweave add` or `remove` to accept the new value",
			strings.Join(synced.Prefixes, ", "), strings.Join(pinned.Prefixes, ", "),
		)
	}
	return synced, nil
}

// LoadPin reads the pin, written before a project could have several
// prefixes or since.
func LoadPin(homeDir, projectHash string) (ProjectConfig, bool, error) {
	var file legacyProjectConfig
	ok, err := pin.Load(homeDir, projectHash, PinKind, &file)
	if err != nil || !ok {
		return ProjectConfig{}, ok, err
	}
	cfg := ProjectConfig{Prefixes: file.Prefixes}
	if file.Prefix != "" && len(file.Prefixes) == 0 {
		cfg.Prefixes = []string{file.Prefix}
	}
	return cfg, true, nil
}

func prefixFlags(prefixes []string) string {
	var b strings.Builder
	for _, prefix := range prefixes {
		b.WriteString(" --prefix " + prefix)
	}
	return b.String()
}
