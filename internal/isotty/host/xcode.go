package host

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/yazawa/isotty/internal/isotty/host/pin"
	"github.com/yazawa/isotty/internal/isotty/host/xcode"
)

// LoadXcodeProjectConfig returns the synced project config once it has
// been checked against the pin this host recorded at `isotty host xcode
// enable`, or nil when the project has no Xcode relay.
func LoadXcodeProjectConfig(projectPath, projectHash, homeDir string) (*xcode.ProjectConfig, error) {
	synced, enabled, err := xcode.LoadProjectConfig(projectPath)
	if err != nil {
		return nil, err
	}
	if !enabled {
		return nil, nil
	}
	cfg, err := xcode.VerifyPinned(homeDir, projectHash, synced)
	if err != nil {
		return nil, err
	}
	return &cfg, nil
}

func runXcode(projectPath, projectHash, homeDir string, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New("host xcode requires a subcommand: enable, disable, or show")
	}
	switch args[0] {
	case "enable":
		return runXcodeEnable(projectPath, projectHash, homeDir, args[1:], stdout, stderr)
	case "disable":
		return runXcodeDisable(projectPath, projectHash, homeDir, args[1:], stdout, stderr)
	case "show":
		return runXcodeShow(projectPath, projectHash, homeDir, args[1:], stdout, stderr)
	default:
		return fmt.Errorf("unknown host xcode subcommand %q", args[0])
	}
}

// runXcodeEnable writes the whole agreement; running it again replaces it.
func runXcodeEnable(projectPath, projectHash, homeDir string, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("host xcode enable", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var allow, destinations, devices, teams specs
	fs.Var(&allow, "allow", "operation the agent may run on the host (repeatable): "+strings.Join(xcode.Operations, ", "))
	fs.Var(&destinations, "destination", "kind of destination it may build for (repeatable): "+strings.Join(xcode.Kinds, ", "))
	fs.Var(&devices, "device", "UDID of a device it may build for and install on (repeatable); `isotty host xcode show` lists the paired ones")
	fs.Var(&teams, "team", "development team the products may be signed for (repeatable)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("host xcode enable does not accept arguments")
	}
	if err := xcode.Available(); err != nil {
		return err
	}
	cfg := xcode.ProjectConfig{Allow: allow, Destinations: destinations, Devices: devices, Teams: teams}
	if err := cfg.Validate(); err != nil {
		return err
	}
	if err := xcode.SaveProjectConfig(projectPath, cfg); err != nil {
		return err
	}
	if err := pin.Save(homeDir, projectHash, xcode.PinKind, cfg); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Enabled the Xcode relay for this project: %s\n", cfg.Summary())
	fmt.Fprintln(stdout, "Run `isotty up` to install the client in the VM.")
	return nil
}

func runXcodeDisable(projectPath, projectHash, homeDir string, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("host xcode disable", flag.ContinueOnError)
	fs.SetOutput(stderr)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("host xcode disable does not accept arguments")
	}
	if err := xcode.RemoveProjectConfig(projectPath); err != nil {
		return err
	}
	if err := pin.Remove(homeDir, projectHash, xcode.PinKind); err != nil {
		return err
	}
	fmt.Fprintln(stdout, "Disabled the Xcode relay for this project. The build output stays until `isotty down`.")
	return nil
}

// runXcodeShow prints the agreement and the devices paired with the Mac,
// to choose from for --device.
func runXcodeShow(projectPath, projectHash, homeDir string, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("host xcode show", flag.ContinueOnError)
	fs.SetOutput(stderr)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("host xcode show does not accept arguments")
	}
	cfg, err := LoadXcodeProjectConfig(projectPath, projectHash, homeDir)
	if err != nil {
		return err
	}
	var agreed []string
	if cfg == nil {
		fmt.Fprintln(stdout, "The Xcode relay is not enabled for this project.")
	} else {
		agreed = cfg.Devices
		fmt.Fprintln(stdout, cfg.Summary())
		fmt.Fprintf(stdout, "pinned: %s\n", pin.Path(homeDir, projectHash, xcode.PinKind))
	}
	if err := xcode.Available(); err != nil {
		return err
	}
	devices, err := xcode.ListDevices(context.Background(), xcode.Host, agreed, xcode.Dir(projectHash))
	if err != nil {
		return err
	}
	fmt.Fprintln(stdout, "devices paired with this Mac:")
	if len(devices) == 0 {
		fmt.Fprintln(stdout, "  none")
	}
	for _, d := range devices {
		mark := " "
		if d.Agreed {
			mark = "*"
		}
		state := "connected"
		if !d.Connected {
			state = "not connected"
		}
		fmt.Fprintf(stdout, "%s %s  %s (%s, %s), %s\n", mark, d.UDID, d.Name, d.Model, d.Platform, state)
	}
	return nil
}
