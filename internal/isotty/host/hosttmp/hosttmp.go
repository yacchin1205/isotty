// Package hosttmp places what a relay keeps on the host for a while in the
// OS's temporary directory, inside a directory only this user can enter:
// what passed through is of no use once the VM is gone, so the OS may
// clear what no running VM came back for, and it stays out of ~/.isotty.
package hosttmp

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// Root is the user's directory under the temporary directory ($TMPDIR,
// else /tmp).
func Root() string {
	return filepath.Join(os.TempDir(), rootName())
}

// Dir is where a relay keeps what it holds for a project.
func Dir(relay, projectHash string) string {
	return filepath.Join(Root(), relay, projectHash)
}

// Prepare makes dir, under Root, inside a Root only this user can enter.
// The temporary directory is shared between users on Linux, and in a
// directory someone else made under the same name they could read what is
// kept, or swap it after it was checked.
func Prepare(dir string) error {
	root := Root()
	if err := os.Mkdir(root, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	info, err := os.Lstat(root)
	if err != nil {
		return err
	}
	if !private(info) {
		return fmt.Errorf("%s is not a directory that only this user can enter; remove it", root)
	}
	return os.MkdirAll(dir, 0o700)
}
