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
	"github.com/yazawa/isotty/internal/isotty/host/dok"
	vmcfg "github.com/yazawa/isotty/internal/isotty/vm"
)

func runChildren(projectPath, projectHash, homeDir string, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New("host children requires a subcommand: login, add, remove, clear, or show")
	}
	switch args[0] {
	case "login":
		return runChildrenLogin(homeDir, args[1:], stdout, stderr)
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

// checkDok tries the keys against DOK and the bucket. Tests replace it.
var checkDok = dok.Check

// secretOf asks for a secret without showing it. Tests replace it.
var secretOf = readSecret

// runChildrenLogin keeps the keys DOK tasks are run with, once they were
// seen to work.
func runChildrenLogin(homeDir string, args []string, stdout, stderr io.Writer) error {
	var cfg dok.HostConfig
	fs, err := parseFlags("children", "login", args, stderr, func(fs *flag.FlagSet) {
		fs.StringVar(&cfg.Bucket, "dok-bucket", "", "bucket of Sakura's object storage the inputs of DOK tasks wait in")
		fs.StringVar(&cfg.Zone, "dok-zone", "is1a", "zone of Sakura Cloud the DOK tasks run in")
		fs.StringVar(&cfg.Endpoint, "dok-endpoint", "s3.isk01.sakurastorage.jp", "endpoint of the object storage site the bucket is in")
		fs.StringVar(&cfg.Region, "dok-region", "jp-north-1", "region of that site")
		fs.Usage = func() {
			fmt.Fprint(stderr, `Usage: isotty host children login --dok-bucket <bucket> [--dok-zone <zone>] [--dok-endpoint <host> --dok-region <region>]

Stores what DOK tasks are run with in ~/.isotty/dok.yaml, which stays on
the host: an API key of Sakura Cloud, and the key of a bucket a task's
input waits in. Both are asked for, not passed as arguments, so they do
not enter the shell history, and are tried before they are kept. Logging
in again replaces them.

In the control panel of Sakura Cloud:
  1. "API keys": create one with the access level "resource view" and,
     under access to services, "Koukaryoku DOK" alone. It gives an access
     token and an access token secret.
  2. "Object storage": create a bucket, and for it a permission that may
     read and write it. It gives an access key ID and a secret access key.
     A site other than Ishikari 1 has an endpoint and a region of its own.

`)
			fs.PrintDefaults()
		}
	})
	if err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("host children login does not accept arguments")
	}
	if cfg.Bucket == "" {
		return errors.New("name the bucket the inputs of DOK tasks wait in: --dok-bucket <bucket>")
	}
	for _, ask := range []struct {
		prompt string
		into   *string
	}{
		{"Access token of the API key: ", &cfg.AccessToken},
		{"Access token secret: ", &cfg.AccessTokenSecret},
		{"Access key ID of the bucket's permission: ", &cfg.AccessKeyID},
		{"Secret access key: ", &cfg.SecretAccessKey},
	} {
		if *ask.into, err = secretOf(ask.prompt, stdout); err != nil {
			return err
		}
	}
	if err := checkDok(cfg); err != nil {
		return err
	}
	if err := dok.SaveHostConfig(homeDir, cfg); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Logged in to DOK in %s and to the bucket %s; the keys are kept in %s\n", cfg.Zone, cfg.Bucket, dok.HostConfigPath(homeDir))
	return nil
}

// given tells which flags the command line set, as against those left at
// their defaults.
func given(fs *flag.FlagSet) map[string]bool {
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	return set
}

// runChildrenAdd adds what the agent may create children of, one kind at
// a call: machine types a child VM may have, or plans a DOK task may use,
// with the limits given beside them. The first ones of a kind come with
// limits of their own unless told otherwise; later ones leave the limits
// as they are.
func runChildrenAdd(projectPath, projectHash, homeDir string, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("host children add", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var machineTypes, plans specs
	var expose ports
	fs.Var(&machineTypes, "machine-type", "machine type a child VM may have (repeatable)")
	fs.Var(&plans, "dok-plan", "plan a DOK task may use, h100-80gb say (repeatable)")
	max := fs.Int("max", 1, "how many child VMs the project may have at once, or how many DOK tasks waiting or running")
	diskSize := fs.String("boot-disk-size", "", "largest boot disk a child VM may have, for example 200GB; the size of the project's own VM when the first machine type is added")
	fs.Var(&expose, "expose", "port a child VM may open to the world (repeatable); 80 and 443 when the first machine type is added")
	timeLimit := fs.String("time-limit", "30m", "longest a DOK task may run, for example 30m or 2h; 10m at least")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("host children add does not accept arguments")
	}
	set := given(fs)
	switch {
	case len(machineTypes) == 0 && len(plans) == 0:
		return errors.New("name what the agent may create: --machine-type <type> for a child VM, or --dok-plan <plan> for a DOK task")
	case len(machineTypes) != 0 && len(plans) != 0:
		return errors.New("add one kind at a time: the limits beside --machine-type are the child VMs', those beside --dok-plan the DOK tasks'")
	case len(plans) != 0 && (set["boot-disk-size"] || set["expose"]):
		return errors.New("--boot-disk-size and --expose are limits of child VMs, not of DOK tasks")
	case len(machineTypes) != 0 && set["time-limit"]:
		return errors.New("--time-limit is a limit of DOK tasks, not of child VMs")
	}
	cfg, err := child.File.LoadPin(homeDir, projectHash)
	if err != nil {
		return err
	}
	if len(plans) != 0 {
		// Without the host's login the plans could be added and nothing
		// would run.
		if _, err := dok.LoadHostConfig(homeDir); err != nil {
			return err
		}
		if cfg.Dok == nil {
			cfg.Dok = &dok.Tasks{Max: *max, MaxTimeLimit: *timeLimit}
		}
		for _, plan := range plans {
			if !slices.Contains(cfg.Dok.Plans, plan) {
				cfg.Dok.Plans = append(cfg.Dok.Plans, plan)
			}
		}
		if set["max"] {
			cfg.Dok.Max = *max
		}
		if set["time-limit"] {
			cfg.Dok.MaxTimeLimit = *timeLimit
		}
		if err := child.File.Save(projectPath, projectHash, homeDir, cfg); err != nil {
			return err
		}
		fmt.Fprintln(stdout, cfg.Dok.Summary())
		fmt.Fprintln(stdout, "Run `isotty up` to install the client in the VM.")
		return nil
	}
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
// VM may have, and plans from what a DOK task may use. A kind whose last
// machine type or plan goes is gone, with its limits.
func runChildrenRemove(projectPath, projectHash, homeDir string, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("host children remove", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var machineTypes, plans specs
	var expose ports
	fs.Var(&machineTypes, "machine-type", "machine type a child VM may no longer have (repeatable)")
	fs.Var(&expose, "expose", "port a child VM may no longer open to the world (repeatable)")
	fs.Var(&plans, "dok-plan", "plan a DOK task may no longer use (repeatable)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("host children remove does not accept arguments")
	}
	if len(machineTypes) == 0 && len(expose) == 0 && len(plans) == 0 {
		return errors.New("name what to remove: --machine-type <type>, --expose <port> or --dok-plan <plan>")
	}
	cfg, err := child.File.LoadPin(homeDir, projectHash)
	if err != nil {
		return err
	}
	if len(plans) != 0 && cfg.Dok == nil {
		return errors.New("this project may run no DOK tasks")
	}
	for _, plan := range plans {
		i := slices.Index(cfg.Dok.Plans, plan)
		if i < 0 {
			return fmt.Errorf("plan %s is not one a DOK task of this project may use", plan)
		}
		cfg.Dok.Plans = slices.Delete(cfg.Dok.Plans, i, i+1)
	}
	if cfg.Dok != nil && len(cfg.Dok.Plans) == 0 {
		cfg.Dok = nil
	}
	if (len(machineTypes) != 0 || len(expose) != 0) && cfg.VMs == nil {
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
	if cfg.VMs != nil && len(cfg.VMs.MachineTypes) == 0 {
		cfg.VMs = nil
	}
	if cfg.Empty() {
		return errors.New("that leaves nothing the agent may create; run `isotty host children clear` for the project to have no children")
	}
	if err := child.File.Save(projectPath, projectHash, homeDir, cfg); err != nil {
		return err
	}
	fmt.Fprintln(stdout, cfg.Summary())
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
	if tasks := cfg.Dok; tasks != nil {
		fmt.Fprintf(stdout, "dok:\n  max: %d\n  plans: %s\n  max_time_limit: %s\n", tasks.Max, strings.Join(tasks.Plans, ", "), tasks.MaxTimeLimit)
	}
	fmt.Fprintf(stdout, "pinned: %s\n", child.File.PinPath(homeDir, projectHash))
	return nil
}
