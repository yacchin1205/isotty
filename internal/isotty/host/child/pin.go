package child

import "github.com/yazawa/isotty/internal/isotty/host/pin"

// PinKind names the host pin of the project config; see package pin.
const PinKind = "children"

// File is the project's setting of this kind and its pin.
var File = pin.File[ProjectConfig]{
	Kind:  pin.Kind{Name: PinKind, Title: "child VMs", Accept: "`isotty host children enable` again"},
	Check: ProjectConfig.Validate,
}

// Empty is never so: the kind is on with its limits, or it has no file.
func (c ProjectConfig) Empty() bool { return false }
