// Package readme holds the README of this isotty, which up also gives the
// agents in the VM: the one account of how isotty is used.
package readme

import _ "embed"

//go:embed README.md
var Text string
