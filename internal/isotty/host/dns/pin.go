package dns

import "github.com/yazawa/isotty/internal/isotty/host/pin"

// PinKind names the host pin of the project config; see package pin.
const PinKind = "dns"

// File is the project's setting of this kind and its pin.
var File = pin.File[ProjectConfig]{
	Kind:  pin.Kind{Name: PinKind, Title: "DNS", Accept: "`isotty host dns add` or `remove`"},
	Check: ProjectConfig.validate,
}

func (c ProjectConfig) Empty() bool { return len(c.Zones) == 0 }
