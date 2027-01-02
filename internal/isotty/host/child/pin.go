package child

import "github.com/yazawa/isotty/internal/isotty/host/pin"

// PinKind names the host pin of the project config; see package pin.
const PinKind = "children"

// File is the project's setting of this kind and its pin.
var File = pin.File[ProjectConfig]{
	Kind:  pin.Kind{Name: PinKind, Title: "children", Accept: "`isotty host children add` again"},
	Check: ProjectConfig.Validate,
}

// Empty is a setting that names no kind of child.
func (c ProjectConfig) Empty() bool { return c.VMs == nil && c.Dok == nil }
