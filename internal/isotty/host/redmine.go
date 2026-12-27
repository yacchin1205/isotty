package host

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/yazawa/isotty/internal/isotty/host/redmine"
)

func runRedmine(projectPath, projectHash, homeDir string, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New("host redmine requires a subcommand: login, add, remove, clear, or show")
	}
	switch args[0] {
	case "login":
		return runRedmineLogin(homeDir, args[1:], stdout, stderr)
	case "add":
		return runRedmineAdd(projectPath, projectHash, homeDir, args[1:], stdout, stderr)
	case "remove":
		return runRedmineRemove(projectPath, projectHash, homeDir, args[1:], stdout, stderr)
	case "clear":
		return runRedmineClear(projectPath, projectHash, homeDir, args[1:], stdout, stderr)
	case "show":
		return runRedmineShow(projectPath, projectHash, homeDir, args[1:], stdout, stderr)
	default:
		return fmt.Errorf("unknown host redmine subcommand %q", args[0])
	}
}

func redmineFlags(name string, args []string, stderr io.Writer, define func(*flag.FlagSet)) (*flag.FlagSet, bool, error) {
	fs := flag.NewFlagSet("host redmine "+name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	define(fs)
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil, false, nil
		}
		return nil, false, err
	}
	return fs, true, nil
}

// runRedmineLogin records the Redmine URL and the API key after the
// Redmine has confirmed whose key it is. The key is read from the
// terminal without echo, or from stdin when that is not a terminal, so it
// never appears in a shell history.
func runRedmineLogin(homeDir string, args []string, stdout, stderr io.Writer) error {
	fs, ok, err := redmineFlags("login", args, stderr, func(fs *flag.FlagSet) {
		fs.Usage = func() {
			fmt.Fprint(stderr, `Usage: isotty host redmine login <url>

Stores the Redmine URL and your API key in ~/.isotty/redmine.yaml, which
stays on the host. The key is under "My account" on the Redmine; it is
asked for, not passed as an argument, so it does not enter the shell
history. Logging in again replaces the URL and the key.
`)
		}
	})
	if err != nil || !ok {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("host redmine login takes the Redmine URL as its one argument")
	}
	url := strings.TrimRight(fs.Arg(0), "/")
	if !strings.HasPrefix(url, "https://") && !strings.HasPrefix(url, "http://") {
		return fmt.Errorf("%s is not an http(s) URL", url)
	}
	key, err := readSecret("API key: ", stdout)
	if err != nil {
		return err
	}
	cfg := redmine.HostConfig{URL: url, APIKey: key}
	login, err := redmine.WhoAmI(cfg)
	if err != nil {
		return err
	}
	if err := redmine.SaveHostConfig(homeDir, cfg); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Logged in to %s as %s; the key is kept in %s\n", url, login, redmine.HostConfigPath(homeDir))
	return nil
}

func redmineProjectFlags(name, approveUsage string, args []string, stderr io.Writer) ([]string, bool, bool, error) {
	var projects specs
	var approve bool
	fs, ok, err := redmineFlags(name, args, stderr, func(fs *flag.FlagSet) {
		fs.Var(&projects, "project", "identifier of a project to "+name+" (repeatable)")
		if approveUsage != "" {
			fs.BoolVar(&approve, "approve", false, approveUsage)
		}
	})
	if err != nil || !ok {
		return nil, false, ok, err
	}
	if fs.NArg() != 0 {
		return nil, false, false, fmt.Errorf("host redmine %s does not accept arguments", name)
	}
	if len(projects) == 0 {
		return nil, false, false, errors.New("name at least one project with --project <identifier>")
	}
	for _, identifier := range projects {
		if err := redmine.ValidateIdentifier(identifier); err != nil {
			return nil, false, false, fmt.Errorf("--project: %w", err)
		}
	}
	return projects, approve, true, nil
}

// runRedmineAdd pins the named projects, each read with the host key
// first. What the command says is all that holds of them from then on:
// pinned again without --approve, a project that was approved is not.
func runRedmineAdd(projectPath, projectHash, homeDir string, args []string, stdout, stderr io.Writer) error {
	projects, approve, ok, err := redmineProjectFlags("add", "hand the VM what it reads of these projects without your review in `isotty review`", args, stderr)
	if err != nil || !ok {
		return err
	}
	hostCfg, err := redmine.LoadHostConfig(homeDir)
	if err != nil {
		return err
	}
	cfg, err := redmine.LoadPin(homeDir, projectHash)
	if err != nil {
		return err
	}
	for _, identifier := range projects {
		project, err := redmine.Verify(hostCfg, identifier)
		if err != nil {
			return err
		}
		before := cfg.Approves(project.Identifier)
		cfg.Put(project.Identifier)
		cfg.SetApproved(project.Identifier, approve)
		fmt.Fprintf(stdout, "Pinned %s (%s)\n", project.Identifier, project.Name)
		switch {
		case approve:
			fmt.Fprintf(stdout, "The VM reads %s without your review\n", project.Identifier)
		case before:
			fmt.Fprintf(stdout, "%s was read without your review, and is pinned without --approve now: its reads wait for your review\n", project.Identifier)
		}
	}
	if err := redmine.Save(projectPath, projectHash, homeDir, cfg); err != nil {
		return err
	}
	fmt.Fprintln(stdout, "The VM may read:")
	printProjects(stdout, cfg)
	fmt.Fprintln(stdout, "Run `isotty up` to install the client in the VM.")
	return nil
}

func runRedmineRemove(projectPath, projectHash, homeDir string, args []string, stdout, stderr io.Writer) error {
	projects, _, ok, err := redmineProjectFlags("remove", "", args, stderr)
	if err != nil || !ok {
		return err
	}
	cfg, err := redmine.LoadPin(homeDir, projectHash)
	if err != nil {
		return err
	}
	// Every project is checked before any is removed: nothing is said
	// done that a later one's refusal leaves undone.
	for _, identifier := range projects {
		if !cfg.Pinned(identifier) {
			return fmt.Errorf("project %s is not pinned for this project", identifier)
		}
	}
	for _, identifier := range projects {
		cfg.Delete(identifier)
		fmt.Fprintf(stdout, "Removed %s\n", identifier)
	}
	if err := redmine.Save(projectPath, projectHash, homeDir, cfg); err != nil {
		return err
	}
	fmt.Fprintln(stdout, "Run `isotty up` for the change to take effect.")
	if len(cfg.Projects) == 0 {
		fmt.Fprintln(stdout, "No Redmine project is pinned for this project any more.")
	}
	return nil
}

func runRedmineClear(projectPath, projectHash, homeDir string, args []string, stdout, stderr io.Writer) error {
	fs, ok, err := redmineFlags("clear", args, stderr, func(*flag.FlagSet) {})
	if err != nil || !ok {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("host redmine clear does not accept arguments")
	}
	if err := redmine.Save(projectPath, projectHash, homeDir, redmine.ProjectConfig{}); err != nil {
		return err
	}
	fmt.Fprintln(stdout, "Removed every pinned Redmine project.")
	return nil
}

func runRedmineShow(projectPath, projectHash, homeDir string, args []string, stdout, stderr io.Writer) error {
	fs, ok, err := redmineFlags("show", args, stderr, func(*flag.FlagSet) {})
	if err != nil || !ok {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("host redmine show does not accept arguments")
	}
	cfg, err := redmine.LoadPinned(projectPath, projectHash, homeDir)
	if err != nil {
		return err
	}
	if cfg == nil {
		fmt.Fprintln(stdout, "No Redmine project is pinned for this project.")
		return nil
	}
	hostCfg, err := redmine.LoadHostConfig(homeDir)
	if err != nil {
		return err
	}
	fmt.Fprintln(stdout, "projects:")
	printProjects(stdout, *cfg)
	fmt.Fprintf(stdout, "redmine: %s\n", hostCfg.URL)
	fmt.Fprintf(stdout, "pinned: %s\n", redmine.PinPath(homeDir, projectHash))
	fmt.Fprintf(stdout, "credential: %s\n", redmine.HostConfigPath(homeDir))
	fmt.Fprintf(stdout, "salt: %s\n", redmine.SaltPath(homeDir, projectHash))
	return nil
}

func printProjects(w io.Writer, cfg redmine.ProjectConfig) {
	for _, identifier := range cfg.Projects {
		review := "every read waits for `isotty review`"
		if cfg.Approves(identifier) {
			review = "read without your review"
		}
		fmt.Fprintf(w, "  %s  (%s)\n", identifier, review)
	}
}
