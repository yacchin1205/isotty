package host

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/yazawa/isotty/internal/isotty/host/dir"
	"github.com/yazawa/isotty/internal/isotty/host/redact"
	"github.com/yazawa/isotty/internal/isotty/host/review"
)

func runDir(projectPath, projectHash, homeDir string, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New("host dir requires a subcommand: add, remove, clear, or show")
	}
	switch args[0] {
	case "add":
		return runDirAdd(projectPath, projectHash, homeDir, args[1:], stdout, stderr)
	case "remove":
		return runDirRemove(projectPath, projectHash, homeDir, args[1:], stdout, stderr)
	case "clear":
		return runDirClear(projectPath, projectHash, homeDir, args[1:], stdout, stderr)
	case "show":
		return runDirShow(projectPath, projectHash, homeDir, args[1:], stdout, stderr)
	default:
		return fmt.Errorf("unknown host dir subcommand %q", args[0])
	}
}

// dirFlags parses the command's flags wherever they stand among its
// arguments, since `add notes ~/notes --approve` reads as naturally as the
// other order, and returns the arguments and whether --approve was given.
func dirFlags(name, approveUsage string, args []string, stderr io.Writer) ([]string, bool, bool, error) {
	fs := flag.NewFlagSet("host dir "+name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	approve := new(bool)
	if approveUsage != "" {
		approve = fs.Bool("approve", false, approveUsage)
	}
	flags := slices.DeleteFunc(slices.Clone(args), func(arg string) bool { return !strings.HasPrefix(arg, "-") })
	rest := slices.DeleteFunc(slices.Clone(args), func(arg string) bool { return strings.HasPrefix(arg, "-") })
	if err := fs.Parse(flags); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil, false, false, nil
		}
		return nil, false, false, err
	}
	return rest, *approve, true, nil
}

// runDirAdd names a directory of this host for the VM to read. What the
// command says is all that holds of the name from then on: named again
// without --approve, a directory that was approved is not, since nothing
// the human said before is taken to stand.
func runDirAdd(projectPath, projectHash, homeDir string, args []string, stdout, stderr io.Writer) error {
	rest, approve, ok, err := dirFlags("add", "hand the VM what it reads of this directory without your review in `isotty review`", args, stderr)
	if err != nil || !ok {
		return err
	}
	if len(rest) != 2 {
		return errors.New("usage: isotty host dir add <name> <path> [--approve]")
	}
	if err := dir.ValidateName(rest[0]); err != nil {
		return err
	}
	path, err := filepath.Abs(rest[1])
	if err != nil {
		return err
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a directory", path)
	}
	cfg, err := dir.LoadPin(homeDir, projectHash)
	if err != nil {
		return err
	}
	before, _ := cfg.Find(rest[0])
	cfg.Put(dir.Dir{Name: rest[0], Path: path, Approve: approve})
	fmt.Fprintf(stdout, "Named %s as %s\n", path, rest[0])
	switch {
	case approve:
		fmt.Fprintf(stdout, "The VM reads %s without your review\n", rest[0])
	case before.Approve:
		fmt.Fprintf(stdout, "%s was read without your review, and is named without --approve now: its reads wait for your review\n", rest[0])
	}
	if err := dir.Save(projectPath, projectHash, homeDir, cfg); err != nil {
		return err
	}
	fmt.Fprintln(stdout, "The VM may read:")
	printDirs(stdout, cfg)
	fmt.Fprintln(stdout, "Run `isotty up` to install the client in the VM.")
	return nil
}

func runDirRemove(projectPath, projectHash, homeDir string, args []string, stdout, stderr io.Writer) error {
	names, _, ok, err := dirFlags("remove", "", args, stderr)
	if err != nil || !ok {
		return err
	}
	if len(names) == 0 {
		return errors.New("usage: isotty host dir remove <name>...")
	}
	cfg, err := dir.LoadPin(homeDir, projectHash)
	if err != nil {
		return err
	}
	// Every name is checked before any is removed: nothing is said done
	// that a later name's refusal leaves undone.
	for _, name := range names {
		if _, ok := cfg.Find(name); !ok {
			return fmt.Errorf("no directory is named %s for this project", name)
		}
	}
	for _, name := range names {
		cfg.Delete(name)
		fmt.Fprintf(stdout, "Removed %s\n", name)
	}
	if err := dir.Save(projectPath, projectHash, homeDir, cfg); err != nil {
		return err
	}
	fmt.Fprintln(stdout, "Run `isotty up` for the change to take effect.")
	if len(cfg.Dirs) == 0 {
		fmt.Fprintln(stdout, "No directory is named for this project any more.")
	}
	return nil
}

func runDirClear(projectPath, projectHash, homeDir string, args []string, stdout, stderr io.Writer) error {
	rest, _, ok, err := dirFlags("clear", "", args, stderr)
	if err != nil || !ok {
		return err
	}
	if len(rest) != 0 {
		return errors.New("host dir clear does not accept arguments")
	}
	if err := dir.Save(projectPath, projectHash, homeDir, dir.ProjectConfig{}); err != nil {
		return err
	}
	fmt.Fprintln(stdout, "Removed every named directory.")
	return nil
}

func runDirShow(projectPath, projectHash, homeDir string, args []string, stdout, stderr io.Writer) error {
	rest, _, ok, err := dirFlags("show", "", args, stderr)
	if err != nil || !ok {
		return err
	}
	if len(rest) != 0 {
		return errors.New("host dir show does not accept arguments")
	}
	cfg, err := dir.LoadPinned(projectPath, projectHash, homeDir)
	if err != nil {
		return err
	}
	if cfg == nil {
		fmt.Fprintln(stdout, "No directory is named for this project.")
		return nil
	}
	fmt.Fprintln(stdout, "directories:")
	printDirs(stdout, *cfg)
	fmt.Fprintf(stdout, "pinned: %s\n", dir.PinPath(homeDir, projectHash))
	fmt.Fprintf(stdout, "gitleaks rules of your own: %s\n", redact.GitleaksConfigPath(homeDir))
	fmt.Fprintf(stdout, "hidden words: %s\n", review.HiddenPath(homeDir, projectHash))
	return nil
}

func printDirs(w io.Writer, cfg dir.ProjectConfig) {
	for _, d := range cfg.Dirs {
		review := "every read waits for `isotty review`"
		if d.Approve {
			review = "read without your review"
		}
		fmt.Fprintf(w, "  %s  %s  (%s)\n", d.Name, d.Path, review)
	}
}
