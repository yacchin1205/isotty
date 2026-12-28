package forge

import (
	"fmt"

	"github.com/yazawa/isotty/internal/isotty/host/pin"
)

// File is the project's setting of the forge and its pin.
func (k Kind) File() pin.File[ProjectConfig] {
	return pin.File[ProjectConfig]{
		Kind:  pin.Kind{Name: k.Name, Title: k.Title, Accept: fmt.Sprintf("`isotty host %s add` or `remove`", k.Name)},
		Check: k.validate,
	}
}

func (c ProjectConfig) Empty() bool { return len(c.Repos) == 0 }
