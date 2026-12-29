package host

import (
	"errors"
	"fmt"
	"io"

	"github.com/yazawa/isotty/internal/isotty/host/browser"
)

const browserHelp = `usage: isotty host browser add <origin>...
       isotty host browser remove <origin>...
       isotty host browser clear
       isotty host browser show

Lets the agent in the VM operate web applications you are logged in to, with
Playwright, in a Chrome window on this machine. An origin is a site, such as
https://review.example.dev.

When the agent first connects, a Chrome window opens with a profile of its
own, empty, and the agent goes to the origin its work is at. Log in there;
the window has none of your everyday browser's tabs or logins. It closes when you close it, when you change the
origins, and when the VM stops, and the login goes with it.

What you agree to by naming an origin:

  * Within the origins, the agent acts as you. isotty does not know what a
    page's buttons do: what you can press there, the agent can.
  * What the window shows, pictures, recordings and the pages' text, goes
    to the VM as the agent takes it, without the filter and without your
    review.

isotty holds back two things: a move out of the origins that follows what
the agent did, and reading the browser's cookies, which would take your
login into the VM. Outside the origins, as on the way through a login, the
window is yours alone to operate. Every move, click, key and capture is
recorded in the audit log.

The origins reach the VM at the next ` + "`isotty up`" + `.
`

func runBrowser(projectPath, projectHash, homeDir string, args []string, stdout io.Writer) error {
	if len(args) == 0 {
		return errors.New("host browser requires a subcommand: add, remove, clear, or show")
	}
	for _, arg := range args {
		if arg == "-h" || arg == "--help" || arg == "-help" {
			fmt.Fprint(stdout, browserHelp)
			return nil
		}
	}
	command, rest := args[0], args[1:]
	if command == "show" {
		if len(rest) != 0 {
			return errors.New("host browser show does not accept arguments")
		}
		cfg, err := browser.File.LoadPinned(projectPath, projectHash, homeDir)
		if err != nil {
			return err
		}
		if cfg == nil {
			fmt.Fprintln(stdout, "No origin is named for this project.")
			return nil
		}
		printOrigins(stdout, *cfg)
		return nil
	}
	cfg, err := browser.File.LoadPin(homeDir, projectHash)
	if err != nil {
		return err
	}
	switch command {
	case "add":
		if len(rest) == 0 {
			return errors.New("usage: isotty host browser add <origin>...")
		}
		for _, raw := range rest {
			origin, err := browser.ParseOrigin(raw)
			if err != nil {
				return err
			}
			cfg.Add(origin)
		}
		if _, err := browser.FindChrome(); err != nil {
			return err
		}
	case "remove":
		if len(rest) == 0 {
			return errors.New("usage: isotty host browser remove <origin>...")
		}
		for _, raw := range rest {
			origin, err := browser.ParseOrigin(raw)
			if err != nil {
				return err
			}
			if !cfg.Remove(origin) {
				return fmt.Errorf("%s is not named for this project; `isotty host browser show` lists what is", origin)
			}
		}
	case "clear":
		if len(rest) != 0 {
			return errors.New("host browser clear does not accept arguments")
		}
		cfg = browser.ProjectConfig{}
	default:
		return fmt.Errorf("unknown host browser subcommand %q", command)
	}
	if err := browser.File.Save(projectPath, projectHash, homeDir, cfg); err != nil {
		return err
	}
	if len(cfg.Origins) == 0 {
		fmt.Fprintln(stdout, "No origin is named for this project any more.")
	} else {
		printOrigins(stdout, cfg)
	}
	fmt.Fprintln(stdout, "Run `isotty up` for the VM to follow.")
	return nil
}

func printOrigins(stdout io.Writer, cfg browser.ProjectConfig) {
	fmt.Fprintln(stdout, "Within these origins the agent acts as you, in the Chrome window you log in to, and sees what it shows:")
	for _, origin := range cfg.Canonical().Origins {
		fmt.Fprintf(stdout, "  %s\n", origin)
	}
}
