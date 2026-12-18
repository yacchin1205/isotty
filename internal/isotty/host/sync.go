package host

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/yazawa/isotty/internal/isotty/host/syncrule"
)

const syncHelp = `usage: isotty host sync add <pattern>...
       isotty host sync remove <pattern>...
       isotty host sync clear
       isotty host sync show

The sync keeps some of the project on the host by default: files that
usually hold secrets, such as .env and keys, and directories that are large
and made again in the VM, such as node_modules. The agent in the VM is told
which of them the project holds. ` + "`add`" + ` lets through those you name, for
this project:

  config/.env      that file
  .env.production  a file or directory of that name, wherever it is
  '.env.*'         every name the pattern fits; * and ? match within a name
  /node_modules/   that directory with what is under it; a leading slash
                   means the project's own, a trailing one a directory

What is let through reaches the VM, and the agent, at the next ` + "`isotty up`" + `.
` + "`show`" + ` lists what is kept by default, what you let through and what the
project holds now that is not synced.
`

func runSync(projectPath, projectHash, homeDir string, args []string, stdout io.Writer) error {
	if len(args) == 0 {
		return errors.New("host sync requires a subcommand: add, remove, clear, or show")
	}
	command, patterns := args[0], args[1:]
	for _, arg := range args {
		if arg == "-h" || arg == "--help" || arg == "-help" {
			fmt.Fprint(stdout, syncHelp)
			return nil
		}
	}
	rules, err := syncrule.Load(homeDir, projectHash)
	if err != nil {
		return err
	}
	switch command {
	case "add":
		if len(patterns) == 0 {
			return errors.New("usage: isotty host sync add <pattern>...")
		}
		for _, pattern := range patterns {
			if err := rules.Add(pattern); err != nil {
				return err
			}
		}
	case "remove":
		if len(patterns) == 0 {
			return errors.New("usage: isotty host sync remove <pattern>...")
		}
		for _, pattern := range patterns {
			if !rules.Remove(pattern) {
				return fmt.Errorf("%s is not let through for this project; `isotty host sync show` lists what is", pattern)
			}
		}
	case "clear":
		if len(patterns) != 0 {
			return errors.New("host sync clear does not accept arguments")
		}
		rules = syncrule.Rules{}
	case "show":
		if len(patterns) != 0 {
			return errors.New("host sync show does not accept arguments")
		}
		fmt.Fprintf(stdout, "kept on the host by default:\n  %s\n", strings.Join(syncrule.Defaults, "  "))
		return printSync(stdout, projectPath, rules)
	default:
		return fmt.Errorf("unknown host sync subcommand %q", command)
	}
	if err := syncrule.Save(homeDir, projectHash, rules); err != nil {
		return err
	}
	if err := printSync(stdout, projectPath, rules); err != nil {
		return err
	}
	fmt.Fprintln(stdout, "Run `isotty up` for the sync to follow.")
	return nil
}

func printSync(stdout io.Writer, projectPath string, rules syncrule.Rules) error {
	kept, err := rules.Scan(projectPath)
	if err != nil {
		return err
	}
	printSyncList(stdout, "let through for this project:", rules.Allow)
	printSyncList(stdout, "not synced, of what the project holds now:", kept)
	return nil
}

func printSyncList(stdout io.Writer, title string, items []string) {
	fmt.Fprintln(stdout, title)
	if len(items) == 0 {
		fmt.Fprintln(stdout, "  nothing")
	}
	for _, item := range items {
		fmt.Fprintf(stdout, "  %s\n", item)
	}
}
