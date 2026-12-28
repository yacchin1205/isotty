package google

import (
	"strings"

	"github.com/yazawa/isotty/internal/isotty/host/pin"
)

// PinKind names the host pin of the project config; see package pin.
const PinKind = "google"

// File is the project's setting of this kind and its pin.
var File = pin.File[ProjectConfig]{
	Kind:  pin.Kind{Name: PinKind, Title: "Google", Accept: "`isotty host google enable` again"},
	Check: ProjectConfig.Validate,
}

// Empty is never so: the kind is on with its account, or it has no file.
func (c ProjectConfig) Empty() bool { return false }

// Canonical spells the kind of credential out, which a file of an earlier
// isotty leaves empty for a key, and puts the scopes in order.
func (c ProjectConfig) Canonical() ProjectConfig {
	c.Credential = c.CredentialKind()
	c.Scopes = c.sortedScopes()
	return c
}

func (c ProjectConfig) Summary() string {
	return c.ServiceAccount + " (" + c.CredentialKind() + ") " + strings.Join(c.sortedScopes(), ",")
}
