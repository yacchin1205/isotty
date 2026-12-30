// Package dns changes DNS records from the VM through the host's login at
// the DNS provider, gcloud's for Cloud DNS and the aws CLI's for Route 53,
// under the names the human pinned. See docs/DNS.md.
package dns

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

const (
	ProviderCloudDNS = "clouddns"
	ProviderRoute53  = "route53"
)

var (
	projectPattern    = regexp.MustCompile(`^[a-z][a-z0-9-]{4,28}[a-z0-9]$`)
	zonePattern       = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)
	hostedZonePattern = regexp.MustCompile(`^[A-Z0-9]{1,32}$`)
	labelPattern      = regexp.MustCompile(`^[a-z0-9_]([a-z0-9_-]*[a-z0-9_])?$`)
)

// Zone is one agreement: in this zone, the VM may change the records at
// these names and at every name under them. The record type is part of
// the ask, not of the agreement: a mistake stays under the name whatever
// the type, and the audit log carries the type. A zone of Cloud DNS is a
// managed zone of a project; one of Route 53 is a hosted zone, by its id.
type Zone struct {
	Project     string   `json:"project,omitempty"`
	ManagedZone string   `json:"managed_zone,omitempty"`
	HostedZone  string   `json:"hosted_zone,omitempty"`
	Names       []string `json:"names"`
}

// ID is the zone as the audit log and the messages name it.
func (z Zone) ID() string {
	if z.HostedZone != "" {
		return z.HostedZone
	}
	return z.Project + "/" + z.ManagedZone
}

// ProjectConfig names the DNS provider the project's zones live at and the
// zones the VM may change records in. One provider per project: a project
// that spans providers is not something IsoTTY sets out to serve.
type ProjectConfig struct {
	Provider string `json:"provider"`
	Zones    []Zone `json:"zones"`
}

// ValidateProjectConfig checks a config assembled on the host before it is written.
func ValidateProjectConfig(cfg ProjectConfig) error {
	return cfg.validate()
}

func (c ProjectConfig) validate() error {
	if c.Provider != ProviderCloudDNS && c.Provider != ProviderRoute53 {
		return fmt.Errorf("provider %q is not supported; %s and %s are", c.Provider, ProviderCloudDNS, ProviderRoute53)
	}
	if len(c.Zones) == 0 {
		return errors.New("zones must name at least one zone")
	}
	seen := map[string]bool{}
	for _, zone := range c.Zones {
		if err := zone.validate(c.Provider); err != nil {
			return err
		}
		for _, name := range zone.Names {
			if seen[name] {
				return fmt.Errorf("name %s is listed twice", name)
			}
			seen[name] = true
		}
	}
	return nil
}

func (z Zone) validate(provider string) error {
	if provider == ProviderRoute53 {
		if !hostedZonePattern.MatchString(z.HostedZone) {
			return fmt.Errorf("invalid hosted zone %q", z.HostedZone)
		}
		if z.Project != "" || z.ManagedZone != "" {
			return fmt.Errorf("hosted zone %s names a project or a managed zone, which are Cloud DNS's", z.HostedZone)
		}
	} else {
		if !projectPattern.MatchString(z.Project) {
			return fmt.Errorf("invalid project %q", z.Project)
		}
		if !zonePattern.MatchString(z.ManagedZone) {
			return fmt.Errorf("invalid managed zone %q", z.ManagedZone)
		}
		if z.HostedZone != "" {
			return fmt.Errorf("managed zone %s names a hosted zone, which is Route 53's", z.ManagedZone)
		}
	}
	if len(z.Names) == 0 {
		return fmt.Errorf("zone %s names no record name", z.ID())
	}
	for _, name := range z.Names {
		if err := ValidateName(name); err != nil {
			return err
		}
	}
	return nil
}

// ValidateName accepts a lower-case name without a trailing dot and
// without wildcards: a pinned name covers everything under it already.
func ValidateName(name string) error {
	if name == "" || name != strings.ToLower(name) || strings.HasSuffix(name, ".") {
		return fmt.Errorf("invalid name %q: write it in lower case without a trailing dot", name)
	}
	for _, label := range strings.Split(name, ".") {
		if label == "*" {
			return fmt.Errorf("invalid name %q: a pinned name covers the names under it, so no wildcard is needed", name)
		}
		if !labelPattern.MatchString(label) {
			return fmt.Errorf("invalid name %q", name)
		}
	}
	return nil
}

// Normalize is the name as the pin and the audit log spell it: lower case,
// no trailing dot.
func Normalize(name string) string {
	return strings.TrimSuffix(strings.ToLower(name), ".")
}

// Allows returns the zone whose agreement covers a name: a pinned name or
// one under it, wildcard labels included.
func (c ProjectConfig) Allows(name string) (Zone, bool) {
	name = Normalize(name)
	for _, zone := range c.Zones {
		for _, pinned := range zone.Names {
			if name == pinned || strings.HasSuffix(name, "."+pinned) {
				return zone, true
			}
		}
	}
	return Zone{}, false
}

// Put adds the names to the zone, creating it when the project has no
// agreement for it yet.
func (c *ProjectConfig) Put(zone Zone) {
	for i, existing := range c.Zones {
		if existing.ID() == zone.ID() {
			for _, name := range zone.Names {
				if !slices.Contains(existing.Names, name) {
					existing.Names = append(existing.Names, name)
				}
			}
			c.Zones[i] = existing
			return
		}
	}
	c.Zones = append(c.Zones, zone)
}

// Delete removes a pinned name; a zone left without names goes with it.
func (c *ProjectConfig) Delete(name string) bool {
	for i, zone := range c.Zones {
		at := slices.Index(zone.Names, name)
		if at < 0 {
			continue
		}
		zone.Names = slices.Delete(slices.Clone(zone.Names), at, at+1)
		if len(zone.Names) == 0 {
			c.Zones = slices.Delete(c.Zones, i, i+1)
		} else {
			c.Zones[i] = zone
		}
		return true
	}
	return false
}

func (c ProjectConfig) sorted() []Zone {
	zones := make([]Zone, len(c.Zones))
	for i, zone := range c.Zones {
		zone.Names = slices.Sorted(slices.Values(zone.Names))
		zones[i] = zone
	}
	slices.SortFunc(zones, func(a, b Zone) int {
		return strings.Compare(a.ID(), b.ID())
	})
	return zones
}

// Canonical puts the zones in order, and the names of each.
func (c ProjectConfig) Canonical() ProjectConfig {
	c.Zones = c.sorted()
	return c
}

func (c ProjectConfig) Summary() string {
	var parts []string
	for _, zone := range c.sorted() {
		parts = append(parts, fmt.Sprintf("%s: %s", zone.ID(), strings.Join(zone.Names, ",")))
	}
	return c.Provider + " " + strings.Join(parts, "; ")
}
