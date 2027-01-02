// Package child creates VMs next to the project's VM for the agent, through
// the host's gcloud login, within the size the human agreed to. A child is
// reachable over SSH from the parent only and goes with it. The project's
// setting of its children is here too, with the child VMs as one kind of
// them and the tasks of package dok as another. See docs/CHILD.md.
package child

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/yazawa/isotty/internal/isotty/host/dok"
)

var (
	machineTypePattern = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
	diskSizePattern    = regexp.MustCompile(`^([1-9][0-9]*)GB$`)
	namePattern        = regexp.MustCompile(`^[a-z]([a-z0-9-]{0,18}[a-z0-9])?$`)
	userPattern        = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)
	imagePattern       = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
)

// ProjectConfig is what the agent may have children of: the kinds the
// human added, each with its limits. A kind that is not there may not be
// created.
type ProjectConfig struct {
	VMs *VMs       `json:"vms,omitempty"`
	Dok *dok.Tasks `json:"dok,omitempty"`
}

// UnmarshalJSON also reads the file from before the kinds had parts of
// their own, the synced one and its pin alike: its fields, at the top,
// are those of the child VMs.
func (c *ProjectConfig) UnmarshalJSON(data []byte) error {
	var file struct {
		VMs             *VMs       `json:"vms"`
		Dok             *dok.Tasks `json:"dok"`
		Max             *int       `json:"max"`
		MachineTypes    []string   `json:"machine_types"`
		MaxBootDiskSize *string    `json:"max_boot_disk_size"`
		Expose          []int      `json:"expose"`
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&file); err != nil {
		return err
	}
	c.VMs, c.Dok = file.VMs, file.Dok
	if file.Max != nil || file.MachineTypes != nil || file.MaxBootDiskSize != nil || file.Expose != nil {
		if file.VMs != nil || file.Dok != nil {
			return errors.New("the child VMs are told of at the top, as before the kinds had parts, beside a part; vms is their part")
		}
		c.VMs = &VMs{MachineTypes: file.MachineTypes, Expose: file.Expose}
		if file.Max != nil {
			c.VMs.Max = *file.Max
		}
		if file.MaxBootDiskSize != nil {
			c.VMs.MaxBootDiskSize = *file.MaxBootDiskSize
		}
	}
	return nil
}

func (c ProjectConfig) Validate() error {
	if c.VMs == nil && c.Dok == nil {
		return errors.New("no kind of child is named")
	}
	if c.VMs != nil {
		if err := c.VMs.Validate(); err != nil {
			return fmt.Errorf("vms: %w", err)
		}
	}
	if c.Dok != nil {
		if err := c.Dok.Validate(); err != nil {
			return fmt.Errorf("dok: %w", err)
		}
	}
	return nil
}

// VMs is the agreement on child VMs: how many, of which machine types,
// with how much disk, with which ports open to the world. What runs on
// them is the agent's business.
type VMs struct {
	Max             int      `json:"max"`
	MachineTypes    []string `json:"machine_types"`
	MaxBootDiskSize string   `json:"max_boot_disk_size"`
	Expose          []int    `json:"expose"`
}

func (c VMs) Validate() error {
	if c.Max < 1 {
		return errors.New("max must be at least 1")
	}
	if len(c.MachineTypes) == 0 {
		return errors.New("machine_types must name at least one machine type")
	}
	for _, machineType := range c.MachineTypes {
		if !machineTypePattern.MatchString(machineType) {
			return fmt.Errorf("invalid machine type %q", machineType)
		}
	}
	if _, err := DiskGB(c.MaxBootDiskSize); err != nil {
		return fmt.Errorf("max_boot_disk_size: %w", err)
	}
	seen := map[int]bool{}
	for _, port := range c.Expose {
		if port < 1 || port > 65535 {
			return fmt.Errorf("invalid port %d", port)
		}
		if seen[port] {
			return fmt.Errorf("port %d is listed twice", port)
		}
		seen[port] = true
	}
	// The ports of a child are recorded in a label, which holds 63 characters.
	if len(strings.Join(strings.Fields(strings.Trim(fmt.Sprint(c.Expose), "[]")), "-")) > 63 {
		return errors.New("expose lists more ports than a label can hold")
	}
	return nil
}

// DiskGB reads a size written as the VM config writes it, such as 200GB.
func DiskGB(size string) (int, error) {
	m := diskSizePattern.FindStringSubmatch(size)
	if m == nil {
		return 0, fmt.Errorf("invalid disk size %q: write it as <number>GB", size)
	}
	return strconv.Atoi(m[1])
}

// Request is what the VM asks for; the relay checks it against the
// agreement before any credential is used.
type Request struct {
	Name         string `json:"name"`
	User         string `json:"user"`
	MachineType  string `json:"machine_type"`
	BootDiskSize string `json:"boot_disk_size"`
	ImageFamily  string `json:"image_family"`
	ImageProject string `json:"image_project"`
	Expose       []int  `json:"expose"`
}

// Allows checks a request against the agreement, `existing` being the
// number of children the parent already has.
func (c VMs) Allows(req Request, existing int) error {
	if !namePattern.MatchString(req.Name) {
		return fmt.Errorf("invalid name %q: lower-case letters, digits and dashes, 20 characters at most", req.Name)
	}
	if !userPattern.MatchString(req.User) {
		return fmt.Errorf("invalid user %q", req.User)
	}
	if existing >= c.Max {
		return fmt.Errorf("this project may have %d child VM(s) and has %d; delete one first", c.Max, existing)
	}
	if !slices.Contains(c.MachineTypes, req.MachineType) {
		return fmt.Errorf("machine type %s is not one this project may use: %s", req.MachineType, strings.Join(c.MachineTypes, ", "))
	}
	size, err := DiskGB(req.BootDiskSize)
	if err != nil {
		return err
	}
	limit, _ := DiskGB(c.MaxBootDiskSize)
	if size > limit {
		return fmt.Errorf("boot disk %s is over the %s this project may use", req.BootDiskSize, c.MaxBootDiskSize)
	}
	if !imagePattern.MatchString(req.ImageFamily) || !imagePattern.MatchString(req.ImageProject) {
		return fmt.Errorf("invalid image %s/%s", req.ImageProject, req.ImageFamily)
	}
	for _, port := range req.Expose {
		if !slices.Contains(c.Expose, port) {
			return fmt.Errorf("port %d is not one this project may expose: %s", port, portList(c.Expose))
		}
	}
	return nil
}

func portList(ports []int) string {
	if len(ports) == 0 {
		return "none"
	}
	parts := make([]string, 0, len(ports))
	for _, port := range ports {
		parts = append(parts, strconv.Itoa(port))
	}
	return strings.Join(parts, ", ")
}

// Canonical puts what each kind lists in order.
func (c ProjectConfig) Canonical() ProjectConfig {
	if c.VMs != nil {
		vms := c.VMs.Canonical()
		c.VMs = &vms
	}
	if c.Dok != nil {
		tasks := c.Dok.Canonical()
		c.Dok = &tasks
	}
	return c
}

// Summary is the setting in one line, for the pin check.
func (c ProjectConfig) Summary() string {
	var parts []string
	if c.VMs != nil {
		parts = append(parts, c.VMs.Summary())
	}
	if c.Dok != nil {
		parts = append(parts, c.Dok.Summary())
	}
	return strings.Join(parts, "; ")
}

// Canonical puts the machine types and the ports in order.
func (c VMs) Canonical() VMs {
	c.MachineTypes = slices.Sorted(slices.Values(c.MachineTypes))
	c.Expose = slices.Sorted(slices.Values(c.Expose))
	return c
}

// Summary is the agreement in one line.
func (c VMs) Summary() string {
	s := c.Canonical()
	return fmt.Sprintf("child VMs: max %d, machine types %s, boot disk up to %s, ports %s", s.Max, strings.Join(s.MachineTypes, ","), s.MaxBootDiskSize, portList(s.Expose))
}
