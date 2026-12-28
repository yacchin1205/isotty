package gateway

import (
	_ "embed"
	"strconv"
	"strings"
)

//go:embed assets/client.py
var clientCommon string

// clientMark is the line of a command's file that the common part takes
// the place of.
const clientMark = "# __ISOTTY_CLIENT__\n"

// portMark stands in a command's file for the port the VM reaches the
// gateway at.
const portMark = "__ISOTTY_GATEWAY_PORT__"

// Client is a VM-side command with the part every command has in common
// put in: how it asks the host, and how it says what kept it from its
// work. The commands are single files in the VM, so the part is put into
// each rather than installed beside them.
func Client(script string) string {
	if strings.Count(script, clientMark) != 1 {
		panic("a VM-side command must mark once where the common part goes: " + strings.TrimSpace(clientMark))
	}
	return strings.Replace(script, clientMark, clientCommon, 1)
}

// AtPort fills in the port the VM reaches the gateway at.
func AtPort(text string) string {
	return strings.ReplaceAll(text, portMark, strconv.Itoa(VMPort))
}
