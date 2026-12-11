package runtimecfg

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// List is what the VM installs with one installer, one entry a line in a
// file of .isotty/: the human edits it with `isotty runtime <name>`, the
// agent with `isotty-runtime <name>` in the VM, and `up` installs it.
type List struct {
	// Name is the subcommand, the file is Name.txt.
	Name string
	// What names an entry in messages.
	What string
	// Validate refuses an entry; nil accepts any spec checkEntry accepts.
	Validate func(entry string) error
}

var (
	AptList       = List{Name: "apt", What: "package"}
	NpmList       = List{Name: "npm", What: "package"}
	PipList       = List{Name: "pip", What: "requirement"}
	ContainerList = List{Name: "container", What: "container engine", Validate: validateContainer}
)

func (l List) Path(projectPath string) string {
	return filepath.Join(projectPath, ".isotty", l.Name+".txt")
}

// checkEntry refuses what the installer would read as an option or as two
// entries: an entry goes to its command line as one argument.
func checkEntry(entry string) error {
	if entry == "" {
		return errors.New("an entry is empty")
	}
	if strings.HasPrefix(entry, "-") {
		return fmt.Errorf("%q starts with -, as an option would", entry)
	}
	if strings.IndexFunc(entry, func(r rune) bool { return r <= ' ' || r == 0x7f }) >= 0 {
		return fmt.Errorf("%q holds a space or a control character", entry)
	}
	return nil
}

func (l List) check(entry string) error {
	if err := checkEntry(entry); err != nil {
		return err
	}
	if l.Validate != nil {
		return l.Validate(entry)
	}
	return nil
}

// Load reads the entries, in order and once each; a line starting with #
// is a comment.
func (l List) Load(projectPath string) ([]string, error) {
	path := l.Path(projectPath)
	file, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	defer file.Close()
	var entries []string
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") || slices.Contains(entries, line) {
			continue
		}
		if err := l.check(line); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		entries = append(entries, line)
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	return entries, nil
}

func (l List) save(projectPath string, entries []string) error {
	path := l.Path(projectPath)
	if len(entries) == 0 {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("remove %s: %w", path, err)
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create %s: %w", filepath.Dir(path), err)
	}
	return os.WriteFile(path, []byte(strings.Join(entries, "\n")+"\n"), 0o644)
}

func (l List) Add(projectPath string, entries []string) error {
	if len(entries) == 0 {
		return fmt.Errorf("runtime %s add needs at least one %s", l.Name, l.What)
	}
	current, err := l.Load(projectPath)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := l.check(entry); err != nil {
			return err
		}
		if !slices.Contains(current, entry) {
			current = append(current, entry)
		}
	}
	return l.save(projectPath, current)
}

func (l List) Remove(projectPath string, entries []string) error {
	if len(entries) == 0 {
		return fmt.Errorf("runtime %s remove needs at least one %s", l.Name, l.What)
	}
	current, err := l.Load(projectPath)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !slices.Contains(current, entry) {
			return fmt.Errorf("%s is not in %s", entry, l.Path(projectPath))
		}
	}
	return l.save(projectPath, slices.DeleteFunc(current, func(e string) bool { return slices.Contains(entries, e) }))
}

func (l List) Clear(projectPath string) error {
	return l.save(projectPath, nil)
}

// Run serves add, remove, clear and show; before, when set, is asked first
// whether the list may be changed now.
func (l List) Run(projectPath string, args []string, stdout io.Writer, before func() error) error {
	usage := fmt.Sprintf("runtime %s requires a subcommand: add, remove, clear, or show", l.Name)
	if len(args) == 0 {
		return errors.New(usage)
	}
	switch args[0] {
	case "add", "remove":
		if before != nil && args[0] == "add" {
			if err := before(); err != nil {
				return err
			}
		}
		change := l.Add
		if args[0] == "remove" {
			change = l.Remove
		}
		if err := change(projectPath, args[1:]); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "%s: %s; `isotty up` installs what is added, and what is removed stays in the VM until `isotty down`\n", args[0], strings.Join(args[1:], " "))
		return nil
	case "clear":
		if len(args) != 1 {
			return fmt.Errorf("runtime %s clear takes no arguments", l.Name)
		}
		return l.Clear(projectPath)
	case "show":
		if len(args) != 1 {
			return fmt.Errorf("runtime %s show takes no arguments", l.Name)
		}
		entries, err := l.Load(projectPath)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			fmt.Fprintln(stdout, entry)
		}
		return nil
	default:
		return fmt.Errorf("unknown runtime %s subcommand %q; %s", l.Name, args[0], usage)
	}
}

func newFlagSet(name string, stderr io.Writer) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	return fs
}
