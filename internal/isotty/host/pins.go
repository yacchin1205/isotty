package host

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/yazawa/isotty/internal/isotty/host/forge"
)

// specs collects a repeatable flag.
type specs []string

func (s *specs) String() string     { return strings.Join(*s, ",") }
func (s *specs) Set(v string) error { *s = append(*s, v); return nil }

// takesEffect is said after a change that takes something from the VM: the
// daemon goes on serving what it read until `up` has it read the project
// again.
const takesEffect = "Run `isotty up` for the change to take effect."

// parseAnywhere parses a command's flags wherever they stand among its
// arguments, since `add notes ~/notes --approve` reads as naturally as the
// other order, and returns the arguments. What follows `--` is arguments
// alone, as it is to every command: a name that begins with a dash is
// given so.
func parseAnywhere(fs *flag.FlagSet, args []string) (rest []string, err error) {
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		// Parse stops at an argument, or past a `--`, which is then the
		// last it took.
		if taken := len(args) - fs.NArg(); taken > 0 && args[taken-1] == "--" {
			return append(rest, fs.Args()...), nil
		}
		if fs.NArg() == 0 {
			return rest, nil
		}
		rest, args = append(rest, fs.Arg(0)), fs.Args()[1:]
	}
}

// parseFlags reads the flags of `isotty host <command> <name>`.
func parseFlags(command, name string, args []string, stderr io.Writer, define func(*flag.FlagSet)) (*flag.FlagSet, error) {
	fs := flag.NewFlagSet("host "+command+" "+name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	define(fs)
	if err := fs.Parse(args); err != nil {
		return nil, err
	}
	return fs, nil
}

// repoPins is the `isotty host <forge> add|remove|clear|show` command for
// one forge: the list handling is shared, the forge supplies how a remote
// resolves to a repository, how a repository is checked before pinning and
// where its credential lives.
type repoPins struct {
	kind forge.Kind
	// resolveRemote turns a remote name of the project into a repository
	// key; nil where repositories are not behind git remotes, which leaves
	// --remote out.
	resolveRemote func(projectPath, remote string) (string, error)
	// verify checks the repository with the host credential and returns its
	// name as the forge spells it.
	verify func(homeDir, projectHash, repo string, access forge.Access) (string, error)
	// credential returns the path of the host credential the relay will
	// use, after checking it can be loaded.
	credential func(homeDir, projectHash string) (string, error)
}

func (p repoPins) run(projectPath, projectHash, homeDir string, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return fmt.Errorf("host %s requires a subcommand: add, remove, clear, or show", p.kind.Name)
	}
	switch args[0] {
	case "add":
		return p.add(projectPath, projectHash, homeDir, args[1:], stdout, stderr)
	case "remove":
		return p.remove(projectPath, projectHash, homeDir, args[1:], stdout, stderr)
	case "clear":
		return p.clear(projectPath, projectHash, homeDir, args[1:], stdout, stderr)
	case "show":
		return p.show(projectPath, projectHash, homeDir, args[1:], stdout, stderr)
	default:
		return fmt.Errorf("unknown host %s subcommand %q", p.kind.Name, args[0])
	}
}

// repoFlags reads the repositories named by --remote and --repo, in that
// order. Remote names are resolved on the host at this moment and never
// stored, because `.git/` is synced with the VM.
func (p repoPins) repoFlags(projectPath string, remotes, repos specs) ([]string, error) {
	var found []string
	for _, name := range remotes {
		repo, err := p.resolveRemote(projectPath, name)
		if err != nil {
			return nil, err
		}
		found = append(found, repo)
	}
	for _, repo := range repos {
		if err := p.kind.ValidateRepo(repo); err != nil {
			return nil, fmt.Errorf("--repo: %w", err)
		}
		found = append(found, repo)
	}
	if len(found) == 0 {
		if p.resolveRemote == nil {
			return nil, errors.New("name at least one repository with --repo <repository>")
		}
		return nil, errors.New("name at least one repository with --remote <name> or --repo <repository>")
	}
	return found, nil
}

// remoteFlag offers --remote where repositories are behind git remotes.
func (p repoPins) remoteFlag(fs *flag.FlagSet, remotes *specs, usage string) {
	if p.resolveRemote != nil {
		fs.Var(remotes, "remote", usage)
	}
}

func (p repoPins) parse(name string, args []string, stderr io.Writer, define func(*flag.FlagSet)) error {
	fs, err := parseFlags(p.kind.Name, name, args, stderr, define)
	if err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("host %s %s does not accept arguments", p.kind.Name, name)
	}
	return nil
}

// add pins the named repositories at the level of --allow, each checked
// with the host credential first; a repository already pinned gets the
// level given here.
func (p repoPins) add(projectPath, projectHash, homeDir string, args []string, stdout, stderr io.Writer) error {
	var remotes, repos specs
	var allow string
	err := p.parse("add", args, stderr, func(fs *flag.FlagSet) {
		p.remoteFlag(fs, &remotes, "remote of the project whose repository to pin (repeatable)")
		fs.Var(&repos, "repo", "repository to pin (repeatable)")
		fs.StringVar(&allow, "allow", string(forge.AccessRead), "what the VM may do there: read, comment, write or admin")
	})
	if err != nil {
		return err
	}
	access := forge.Access(allow)
	if err := forge.ValidateAccess(access); err != nil {
		return fmt.Errorf("--allow: %w", err)
	}
	found, err := p.repoFlags(projectPath, remotes, repos)
	if err != nil {
		return err
	}
	cfg, err := p.kind.File().LoadPin(homeDir, projectHash)
	if err != nil {
		return err
	}
	for _, repo := range found {
		name, err := p.verify(homeDir, projectHash, repo, access)
		if err != nil {
			return err
		}
		cfg.Put(name, access)
		fmt.Fprintf(stdout, "Pinned %s: %s\n", name, access)
	}
	if err := p.kind.File().Save(projectPath, projectHash, homeDir, cfg); err != nil {
		return err
	}
	fmt.Fprintln(stdout, "The VM may reach:")
	printRepos(stdout, cfg)
	fmt.Fprintln(stdout, "Run `isotty up` to install the client in the VM.")
	return nil
}

func (p repoPins) remove(projectPath, projectHash, homeDir string, args []string, stdout, stderr io.Writer) error {
	var remotes, repos specs
	err := p.parse("remove", args, stderr, func(fs *flag.FlagSet) {
		p.remoteFlag(fs, &remotes, "remote of the project whose repository to remove (repeatable)")
		fs.Var(&repos, "repo", "repository to remove (repeatable)")
	})
	if err != nil {
		return err
	}
	found, err := p.repoFlags(projectPath, remotes, repos)
	if err != nil {
		return err
	}
	cfg, err := p.kind.File().LoadPin(homeDir, projectHash)
	if err != nil {
		return err
	}
	// Every repository is checked before any is removed: nothing is said
	// done that a later one's refusal leaves undone.
	for _, repo := range found {
		if _, pinned := cfg.Access(repo); !pinned {
			return fmt.Errorf("repository %s is not pinned for this project", repo)
		}
	}
	for _, repo := range found {
		cfg.Delete(repo)
		fmt.Fprintf(stdout, "Removed %s\n", repo)
	}
	if err := p.kind.File().Save(projectPath, projectHash, homeDir, cfg); err != nil {
		return err
	}
	fmt.Fprintln(stdout, takesEffect)
	if len(cfg.Repos) == 0 {
		fmt.Fprintln(stdout, "No repository is pinned for this project any more.")
	}
	return nil
}

func (p repoPins) clear(projectPath, projectHash, homeDir string, args []string, stdout, stderr io.Writer) error {
	err := p.parse("clear", args, stderr, func(*flag.FlagSet) {})
	if err != nil {
		return err
	}
	if err := p.kind.File().Save(projectPath, projectHash, homeDir, forge.ProjectConfig{}); err != nil {
		return err
	}
	fmt.Fprintln(stdout, "Removed every pinned repository.")
	fmt.Fprintln(stdout, takesEffect)
	return nil
}

func (p repoPins) show(projectPath, projectHash, homeDir string, args []string, stdout, stderr io.Writer) error {
	err := p.parse("show", args, stderr, func(*flag.FlagSet) {})
	if err != nil {
		return err
	}
	cfg, err := p.kind.File().LoadPinned(projectPath, projectHash, homeDir)
	if err != nil {
		return err
	}
	if cfg == nil {
		fmt.Fprintln(stdout, "No repository is pinned for this project.")
		return nil
	}
	credential, err := p.credential(homeDir, projectHash)
	if err != nil {
		return err
	}
	fmt.Fprintln(stdout, "repos:")
	printRepos(stdout, *cfg)
	fmt.Fprintf(stdout, "pinned: %s\n", p.kind.File().PinPath(homeDir, projectHash))
	fmt.Fprintf(stdout, "credential: %s\n", credential)
	return nil
}

func printRepos(w io.Writer, cfg forge.ProjectConfig) {
	for _, repo := range cfg.SortedRepos() {
		fmt.Fprintf(w, "  %s: %s\n", repo, cfg.Repos[repo])
	}
}
