package browser

import "errors"

func (c *chrome) start(path string, args []string) error {
	return errors.New("driving a browser on the host is not available on Windows")
}

func (c *chrome) kill() {}
