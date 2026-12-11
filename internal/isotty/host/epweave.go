package host

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/yazawa/isotty/internal/isotty/host/epweave"
	"github.com/yazawa/isotty/internal/isotty/host/pin"
)

func runEpweave(projectPath, projectHash, homeDir string, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New("host epweave requires a subcommand: add, remove, clear, or show")
	}

	switch args[0] {
	case "add":
		return runEpweaveAdd(projectPath, projectHash, homeDir, args[1:], stdout, stderr)
	case "remove":
		return runEpweaveRemove(projectPath, projectHash, homeDir, args[1:], stdout, stderr)
	case "clear":
		return runEpweaveClear(projectPath, projectHash, homeDir, args[1:], stdout, stderr)
	case "show":
		return runEpweaveShow(projectPath, projectHash, homeDir, args[1:], stdout, stderr)
	default:
		return fmt.Errorf("unknown host epweave subcommand %q", args[0])
	}
}

func epweavePrefixFlags(name string, args []string, stderr io.Writer, usage string) ([]string, error) {
	fs := flag.NewFlagSet("host epweave "+name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	var prefixes specs
	fs.Var(&prefixes, "prefix", usage)
	if err := fs.Parse(args); err != nil {
		return nil, err
	}
	if fs.NArg() != 0 {
		return nil, fmt.Errorf("host epweave %s does not accept arguments", name)
	}
	if len(prefixes) == 0 {
		return nil, fmt.Errorf("host epweave %s requires --prefix", name)
	}
	for _, prefix := range prefixes {
		if err := epweave.ValidatePrefix(prefix); err != nil {
			return nil, err
		}
	}
	return prefixes, nil
}

// currentEpweave is the project's prefixes as this host pinned them, or
// none.
func currentEpweave(homeDir, projectHash string) (epweave.ProjectConfig, error) {
	cfg, _, err := epweave.LoadPin(homeDir, projectHash)
	return cfg, err
}

func saveEpweave(projectPath, projectHash, homeDir string, cfg epweave.ProjectConfig) error {
	if err := epweave.SaveProjectConfig(projectPath, cfg); err != nil {
		return err
	}
	return pin.Save(homeDir, projectHash, epweave.PinKind, cfg)
}

func runEpweaveAdd(projectPath, projectHash, homeDir string, args []string, stdout, stderr io.Writer) error {
	prefixes, err := epweavePrefixFlags("add", args, stderr, "a title prefix the VM may write under, titles becoming <prefix>/<topic>; one of the project's own, or one several projects share (repeatable)")
	if err != nil {
		return err
	}
	cfg, err := currentEpweave(homeDir, projectHash)
	if err != nil {
		return err
	}
	for _, prefix := range prefixes {
		if !slices.Contains(cfg.Prefixes, prefix) {
			cfg.Prefixes = append(cfg.Prefixes, prefix)
		}
	}
	if err := saveEpweave(projectPath, projectHash, homeDir, cfg); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "ep_weave: titles under %s are writable from the VM\n", strings.Join(cfg.TitlePrefixes(), ", "))
	fmt.Fprintf(stdout, "Run `isotty up` to install the client in the VM.\n")
	return nil
}

func runEpweaveRemove(projectPath, projectHash, homeDir string, args []string, stdout, stderr io.Writer) error {
	prefixes, err := epweavePrefixFlags("remove", args, stderr, "a writable title prefix to remove (repeatable)")
	if err != nil {
		return err
	}
	cfg, err := currentEpweave(homeDir, projectHash)
	if err != nil {
		return err
	}
	for _, prefix := range prefixes {
		i := slices.Index(cfg.Prefixes, prefix)
		if i < 0 {
			return fmt.Errorf("prefix %s is not writable for this project", prefix)
		}
		cfg.Prefixes = slices.Delete(cfg.Prefixes, i, i+1)
	}
	if len(cfg.Prefixes) == 0 {
		return errors.New("that leaves no prefix; run `isotty host epweave clear` to stop using ep_weave")
	}
	if err := saveEpweave(projectPath, projectHash, homeDir, cfg); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "ep_weave: titles under %s are writable from the VM\n", strings.Join(cfg.TitlePrefixes(), ", "))
	return nil
}

func runEpweaveClear(projectPath, projectHash, homeDir string, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("host epweave clear", flag.ContinueOnError)
	fs.SetOutput(stderr)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("host epweave clear does not accept arguments")
	}
	if err := epweave.RemoveProjectConfig(projectPath); err != nil {
		return err
	}
	if err := pin.Remove(homeDir, projectHash, epweave.PinKind); err != nil {
		return err
	}
	fmt.Fprintln(stdout, "ep_weave is not used by this project any more.")
	return nil
}

func runEpweaveShow(projectPath, projectHash, homeDir string, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("host epweave show", flag.ContinueOnError)
	fs.SetOutput(stderr)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("host epweave show does not accept arguments")
	}
	cfg, err := LoadEpweaveProjectConfig(projectPath, projectHash, homeDir)
	if err != nil {
		return err
	}
	if cfg == nil {
		fmt.Fprintln(stdout, "ep_weave is not used by this project.")
		return nil
	}
	hostCfg, err := epweave.LoadHostConfig(homeDir)
	if err != nil {
		return err
	}
	fmt.Fprintln(stdout, "prefixes:")
	for _, prefix := range cfg.Prefixes {
		fmt.Fprintf(stdout, "  %s\n", prefix)
	}
	fmt.Fprintf(stdout, "author: %s\n", cfg.Author)
	fmt.Fprintf(stdout, "pinned: %s\n", pin.Path(homeDir, projectHash, epweave.PinKind))
	fmt.Fprintf(stdout, "url: %s\n", hostCfg.URL)
	fmt.Fprintf(stdout, "client_id: %s\n", hostCfg.ClientID)
	return nil
}
