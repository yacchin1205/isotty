package epweave

import "github.com/yazawa/isotty/internal/isotty/host/pin"

// PinKind names the host pin of the project config; see package pin.
const PinKind = "epweave"

// File is the project's setting of this kind and its pin.
var File = pin.File[ProjectConfig]{
	Kind:  pin.Kind{Name: PinKind, Title: "ep_weave", Accept: "`isotty host epweave add` or `remove`"},
	Check: ProjectConfig.Validate,
}

func (c ProjectConfig) Empty() bool { return len(c.Prefixes) == 0 }
