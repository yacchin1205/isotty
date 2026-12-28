// Package browser lets the agent in the VM drive, with Playwright, a
// Chrome window on the host that the human logged in to, within the
// origins the human named. See docs/BROWSER.md.
package browser

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/yazawa/isotty/internal/isotty/host/pin"
)

// Name is the file name under .isotty/ and the pin kind.
const Name = "browser"

// ProjectConfig names the origins the agent may operate.
type ProjectConfig struct {
	Origins []string `json:"origins"`
}

// ParseOrigin reads what the human gave as an origin: a scheme, a host
// and maybe a port, as a browser writes it. A path is refused, since
// naming one would read as a limit to it, which the relay does not hold.
func ParseOrigin(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("invalid origin %q: %w", raw, err)
	}
	if (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || strings.Trim(u.Path, "/") != "" || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("invalid origin %q: give a site as https://host or http://host:port, without a path", raw)
	}
	return originOf(u), nil
}

// originOf writes an origin as browsers do: lowercase, the scheme's own
// port left out.
func originOf(u *url.URL) string {
	host := strings.ToLower(u.Hostname())
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port := u.Port(); port != "" && !(u.Scheme == "https" && port == "443") && !(u.Scheme == "http" && port == "80") {
		host += ":" + port
	}
	return u.Scheme + "://" + host
}

// File is the project's setting of this kind and its pin.
var File = pin.File[ProjectConfig]{
	Kind:  pin.Kind{Name: Name, Title: "the browser", Accept: "`isotty host browser add` or `remove`"},
	Check: ProjectConfig.validate,
}

func (c ProjectConfig) Empty() bool { return len(c.Origins) == 0 }

func (c ProjectConfig) validate() error {
	if len(c.Origins) == 0 {
		return errors.New("origins must name at least one site")
	}
	seen := map[string]bool{}
	for _, origin := range c.Origins {
		parsed, err := ParseOrigin(origin)
		if err != nil {
			return err
		}
		if parsed != origin {
			return fmt.Errorf("origin %s is written %s", origin, parsed)
		}
		if seen[origin] {
			return fmt.Errorf("origin %s is listed twice", origin)
		}
		seen[origin] = true
	}
	return nil
}

// Within reports whether a URL is of one of the origins.
func (c ProjectConfig) Within(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return false
	}
	return slices.Contains(c.Origins, originOf(u))
}

// Add names an origin, and reports whether it was not named yet.
func (c *ProjectConfig) Add(origin string) bool {
	if slices.Contains(c.Origins, origin) {
		return false
	}
	c.Origins = append(c.Origins, origin)
	slices.Sort(c.Origins)
	return true
}

// Remove reports whether the origin was named.
func (c *ProjectConfig) Remove(origin string) bool {
	before := len(c.Origins)
	c.Origins = slices.DeleteFunc(c.Origins, func(o string) bool { return o == origin })
	return len(c.Origins) != before
}

func (c ProjectConfig) Summary() string {
	return strings.Join(c.Origins, ", ")
}

// Canonical is the config itself. The origins stay in their order: the
// window opens at the first, so another order is another setting.
func (c ProjectConfig) Canonical() ProjectConfig { return c }
