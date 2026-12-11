package host

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/yazawa/isotty/internal/isotty/host/extcommand"
)

func runExtcommand(projectHash, homeDir string, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New("host extcommand requires a subcommand: add, remove, or show")
	}
	switch args[0] {
	case "add":
		return runExtcommandAdd(projectHash, homeDir, args[1:], stdout, stderr)
	case "remove":
		return runExtcommandRemove(projectHash, homeDir, args[1:], stdout)
	case "show":
		return runExtcommandShow(projectHash, homeDir, args[1:], stdout)
	default:
		return fmt.Errorf("unknown host extcommand subcommand %q", args[0])
	}
}

func loadExtcommands(homeDir, projectHash string) (extcommand.Config, error) {
	cfg, err := extcommand.Load(homeDir, projectHash)
	if err != nil || cfg == nil {
		return extcommand.Config{Commands: map[string]extcommand.Command{}}, err
	}
	return *cfg, nil
}

const extcommandAddUsage = "host extcommand add <name> --skill <SKILL.md> -- <command> [arguments]"

// runExtcommandAdd registers a command, or replaces one of the same name.
// The command is looked up on PATH here, and its path kept, since the
// daemon that runs it may not have the PATH of the human's shell.
func runExtcommandAdd(projectHash, homeDir string, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return errors.New("usage: isotty " + extcommandAddUsage)
	}
	name := args[0]
	if err := extcommand.ValidateName(name); err != nil {
		return err
	}
	fs := flag.NewFlagSet("host extcommand add", flag.ContinueOnError)
	fs.SetOutput(stderr)
	skill := fs.String("skill", "", "the SKILL.md on the host that tells the agent how to use the command; its front matter needs a description: line, and `isotty up` installs it again from this path each time")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	argv := fs.Args()
	if *skill == "" || len(argv) == 0 {
		return errors.New("usage: isotty " + extcommandAddUsage)
	}
	skillPath, err := filepath.Abs(*skill)
	if err != nil {
		return err
	}
	command := extcommand.Command{Skill: skillPath}
	content, err := command.ReadSkill()
	if err != nil {
		return err
	}
	if _, err := extcommand.VMSkill(name, content); err != nil {
		return fmt.Errorf("%s: %w", skillPath, err)
	}
	path, err := exec.LookPath(argv[0])
	if err != nil {
		return err
	}
	if path, err = filepath.Abs(path); err != nil {
		return err
	}
	command.Argv = append([]string{path}, argv[1:]...)
	cfg, err := loadExtcommands(homeDir, projectHash)
	if err != nil {
		return err
	}
	cfg.Commands[name] = command
	if err := extcommand.Save(homeDir, projectHash, cfg); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "the VM may run %s%s, which runs %s on this host; run `isotty up` to install it in the VM\n", extcommand.Prefix, name, strings.Join(command.Argv, " "))
	return nil
}

func runExtcommandRemove(projectHash, homeDir string, args []string, stdout io.Writer) error {
	if len(args) != 1 {
		return errors.New("usage: isotty host extcommand remove <name>")
	}
	cfg, err := loadExtcommands(homeDir, projectHash)
	if err != nil {
		return err
	}
	if _, ok := cfg.Commands[args[0]]; !ok {
		return fmt.Errorf("%s is not a registered command", args[0])
	}
	delete(cfg.Commands, args[0])
	if err := extcommand.Save(homeDir, projectHash, cfg); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "removed %s; run `isotty up` so that the daemon stops running it for the VM\n", args[0])
	return nil
}

func runExtcommandShow(projectHash, homeDir string, args []string, stdout io.Writer) error {
	if len(args) != 0 {
		return errors.New("usage: isotty host extcommand show")
	}
	cfg, err := loadExtcommands(homeDir, projectHash)
	if err != nil {
		return err
	}
	if len(cfg.Commands) == 0 {
		fmt.Fprintln(stdout, "no commands")
		return nil
	}
	for _, name := range cfg.Names() {
		c := cfg.Commands[name]
		fmt.Fprintf(stdout, "%s%s\n  runs: %s\n  skill: %s\n", extcommand.Prefix, name, strings.Join(c.Argv, " "), c.Skill)
	}
	return nil
}
