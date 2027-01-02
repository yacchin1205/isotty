package host

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/yazawa/isotty/internal/isotty/host/child"
	vmcfg "github.com/yazawa/isotty/internal/isotty/vm"
)

func runChildren(projectPath, projectHash, homeDir string, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New("host children requires a subcommand: add, remove, clear, or show")
	}
	switch args[0] {
	case "add":
		return runChildrenAdd(projectPath, projectHash, homeDir, args[1:], stdout, stderr)
	case "remove":
		return runChildrenRemove(projectPath, projectHash, homeDir, args[1:], stdout, stderr)
	case "clear":
		return runChildrenClear(projectPath, projectHash, homeDir, args[1:], stdout, stderr)
	case "show":
		return runChildrenShow(projectPath, projectHash, homeDir, args[1:], stdout, stderr)
	default:
		return fmt.Errorf("unknown host children subcommand %q", args[0])
	}
}

// ports collects a repeatable port flag.
type ports []int

func (p *ports) String() string {
	parts := make([]string, 0, len(*p))
	for _, port := range *p {
		parts = append(parts, strconv.Itoa(port))
	}
	return strings.Join(parts, ",")
}

func (p *ports) Set(v string) error {
	port, err := strconv.Atoi(v)
	if err != nil {
		return fmt.Errorf("port %q is not a number", v)
	}
	*p = append(*p, port)
	return nil
}

// given tells which flags the command line set, as against those left at
// their defaults.
func given(fs *flag.FlagSet) map[string]bool {
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	return set
}

// runChildrenAdd adds machine types a child VM may have, with the limits
// given beside them. The first ones of a project come with one child at a
// time, a disk as large as the project's own VM has, and the web ports
// open, unless told otherwise; later ones leave the limits as they are.
func runChildrenAdd(projectPath, projectHash, homeDir string, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("host children add", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var machineTypes specs
	var expose ports
	fs.Var(&machineTypes, "machine-type", "machine type a child VM may have (repeatable)")
	max := fs.Int("max", 1, "how many child VMs the project may have at once")
	diskSize := fs.String("boot-disk-size", "", "largest boot disk a child VM may have, for example 200GB; the size of the project's own VM when the first machine type is added")
	fs.Var(&expose, "expose", "port a child VM may open to the world (repeatable); 80 and 443 when the first machine type is added")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("host children add does not accept arguments")
	}
	if len(machineTypes) == 0 {
		return errors.New("name what the agent may create: --machine-type <type> for a child VM")
	}
	cfg, err := child.File.LoadPin(homeDir, projectHash)
	if err != nil {
		return err
	}
	set := given(fs)
	if cfg.VMs == nil {
		vm, err := vmcfg.Load(projectPath)
		if err != nil {
			return err
		}
		cfg.VMs = &child.VMs{Max: *max, MaxBootDiskSize: *vm.GCP.BootDiskSize, Expose: []int{80, 443}}
		if set["expose"] {
			cfg.VMs.Expose = nil
		}
	}
	for _, machineType := range machineTypes {
		if !slices.Contains(cfg.VMs.MachineTypes, machineType) {
			cfg.VMs.MachineTypes = append(cfg.VMs.MachineTypes, machineType)
		}
	}
	if set["max"] {
		cfg.VMs.Max = *max
	}
	if set["boot-disk-size"] {
		cfg.VMs.MaxBootDiskSize = *diskSize
	}
	for _, port := range expose {
		if !slices.Contains(cfg.VMs.Expose, port) {
			cfg.VMs.Expose = append(cfg.VMs.Expose, port)
		}
	}
	if err := child.File.Save(projectPath, projectHash, homeDir, cfg); err != nil {
		return err
	}
	fmt.Fprintln(stdout, cfg.VMs.Summary())
	fmt.Fprintln(stdout, "Run `isotty up` to install the client in the VM.")
	return nil
}

// runChildrenRemove takes machine types and open ports from what a child
// VM may have.
func runChildrenRemove(projectPath, projectHash, homeDir string, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("host children remove", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var machineTypes specs
	var expose ports
	fs.Var(&machineTypes, "machine-type", "machine type a child VM may no longer have (repeatable)")
	fs.Var(&expose, "expose", "port a child VM may no longer open to the world (repeatable)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("host children remove does not accept arguments")
	}
	if len(machineTypes) == 0 && len(expose) == 0 {
		return errors.New("name what to remove: --machine-type <type> or --expose <port>")
	}
	cfg, err := child.File.LoadPin(homeDir, projectHash)
	if err != nil {
		return err
	}
	if cfg.VMs == nil {
		return errors.New("this project may have no child VMs")
	}
	for _, machineType := range machineTypes {
		i := slices.Index(cfg.VMs.MachineTypes, machineType)
		if i < 0 {
			return fmt.Errorf("machine type %s is not one a child VM of this project may have", machineType)
		}
		cfg.VMs.MachineTypes = slices.Delete(cfg.VMs.MachineTypes, i, i+1)
	}
	for _, port := range expose {
		i := slices.Index(cfg.VMs.Expose, port)
		if i < 0 {
			return fmt.Errorf("port %d is not one a child VM of this project may open", port)
		}
		cfg.VMs.Expose = slices.Delete(cfg.VMs.Expose, i, i+1)
	}
	if len(cfg.VMs.MachineTypes) == 0 {
		return errors.New("that leaves no machine type; run `isotty host children clear` for the project to have no children")
	}
	if err := child.File.Save(projectPath, projectHash, homeDir, cfg); err != nil {
		return err
	}
	fmt.Fprintln(stdout, cfg.VMs.Summary())
	fmt.Fprintln(stdout, takesEffect)
	return nil
}

func runChildrenClear(projectPath, projectHash, homeDir string, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("host children clear", flag.ContinueOnError)
	fs.SetOutput(stderr)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("host children clear does not accept arguments")
	}
	if err := child.File.Save(projectPath, projectHash, homeDir, child.ProjectConfig{}); err != nil {
		return err
	}
	fmt.Fprintln(stdout, "This project may have no children now. Children that exist stay until `isotty stop` or `down`.")
	fmt.Fprintln(stdout, takesEffect)
	return nil
}

func runChildrenShow(projectPath, projectHash, homeDir string, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("host children show", flag.ContinueOnError)
	fs.SetOutput(stderr)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("host children show does not accept arguments")
	}
	cfg, err := child.File.LoadPinned(projectPath, projectHash, homeDir)
	if err != nil {
		return err
	}
	if cfg == nil {
		fmt.Fprintln(stdout, "This project may have no children.")
		return nil
	}
	if vms := cfg.VMs; vms != nil {
		fmt.Fprintf(stdout, "vms:\n  max: %d\n  machine_types: %s\n  max_boot_disk_size: %s\n  expose: %s\n", vms.Max, strings.Join(vms.MachineTypes, ", "), vms.MaxBootDiskSize, (*ports)(&vms.Expose).String())
	}
	fmt.Fprintf(stdout, "pinned: %s\n", child.File.PinPath(homeDir, projectHash))
	return nil
}
