package gas

import (
	"fmt"
	"strings"

	"github.com/yazawa/isotty/internal/isotty/host/pin"
)

// PinKind names the host pin of the project config; see package pin.
const PinKind = "gas"

// File is the project's setting of this kind and its pin.
var File = pin.File[ProjectConfig]{
	Kind:  pin.Kind{Name: PinKind, Title: "Apps Script", Accept: "`isotty host gas add` or `remove`"},
	Check: ProjectConfig.validate,
}

func (c ProjectConfig) Empty() bool { return len(c.Scripts) == 0 }

// Canonical puts the scripts in order, and the scopes of each.
func (c ProjectConfig) Canonical() ProjectConfig {
	c.Scripts = c.sorted()
	return c
}

func (c ProjectConfig) Summary() string {
	var parts []string
	for _, script := range c.sorted() {
		parts = append(parts, fmt.Sprintf("%s as %s via %s [%s]", script.ID, script.Account, script.Client, strings.Join(script.Scopes, ",")))
	}
	return strings.Join(parts, "; ")
}
