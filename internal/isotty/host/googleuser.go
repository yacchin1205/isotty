package host

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/yazawa/isotty/internal/isotty/host/browser"
	"github.com/yazawa/isotty/internal/isotty/host/googleuser"
)

func runGoogleUser(projectPath, homeDir string, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New("host google-user requires a subcommand: login, logout, or show")
	}
	switch args[0] {
	case "login":
		return runGoogleUserLogin(projectPath, homeDir, args[1:], stdout, stderr)
	case "logout":
		return runGoogleUserLogout(homeDir, args[1:], stdout, stderr)
	case "show":
		return runGoogleUserShow(homeDir, args[1:], stdout, stderr)
	default:
		return fmt.Errorf("unknown host google-user subcommand %q", args[0])
	}
}

func googleUserFlags(name string, args []string, stderr io.Writer, define func(*flag.FlagSet)) (*flag.FlagSet, bool, error) {
	fs := flag.NewFlagSet("host google-user "+name, flag.ContinueOnError)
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

// browserConsent asks for a consent in the host's browser.
func browserConsent(stdout io.Writer) googleuser.Consenter {
	return googleuser.Consent(context.Background(), func(url string) error {
		return browser.OpenInBrowser(context.Background(), url)
	}, stdout)
}

const googleUserClientGuide = `The OAuth client is one you make for yourself, once per Google account:
  1. Signed in to the browser as that account, open
     https://console.cloud.google.com/auth/overview/personal
     and create a Personal mode app. It makes a project and an OAuth
     client; only the account that made it can consent, and Google needs
     no verification of it.
  2. Make sure the OAuth client is of type "Desktop app", and download its
     JSON. Keep it outside the project, which is synced into the VM.
  3. In that project, enable the API of each service you will let the VM
     reach, such as the Gmail API (APIs & Services > Library).
`

// runGoogleUserLogin asks the human, in the browser, who they are, and
// keeps the account's refresh token on the host. Services ask for their
// own scopes when a project first pins them.
func runGoogleUserLogin(projectPath, homeDir string, args []string, stdout, stderr io.Writer) error {
	fs, ok, err := googleUserFlags("login", args, stderr, func(fs *flag.FlagSet) {
		fs.Usage = func() {
			fmt.Fprint(stderr, `Usage: isotty host google-user login <client JSON>
Signs in to your own Google account with an OAuth client you made, and
keeps the refresh token in ~/.isotty/google-user/<address>.json, which
stays on the host and never reaches the VM. The consent asks only who you
are; a service such as `+"`isotty host gmail add`"+` asks for its own scopes the
first time a project pins it. Logging in again as the same account
replaces its token and keeps what was granted before.

`+googleUserClientGuide)
		}
	})
	if err != nil || !ok {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("host google-user login takes the client JSON as its one argument; see `isotty host google-user login --help`")
	}
	client, err := googleuser.ReadClient(projectPath, fs.Arg(0))
	if err != nil {
		return err
	}
	account, err := googleuser.Login(client, browserConsent(stdout))
	if err != nil {
		return err
	}
	if err := googleuser.SaveAccount(homeDir, account); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Logged in as %s; the token is kept in %s\n", account.Address, googleuser.AccountPath(homeDir, account.Address))
	return nil
}

// runGoogleUserLogout ends the consent at Google, for every scope, and
// forgets the account. Projects that pin it stop reaching it.
func runGoogleUserLogout(homeDir string, args []string, stdout, stderr io.Writer) error {
	fs, ok, err := googleUserFlags("logout", args, stderr, func(*flag.FlagSet) {})
	if err != nil || !ok {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("host google-user logout takes the account's address as its one argument")
	}
	account, err := googleuser.LoadAccount(homeDir, fs.Arg(0))
	if err != nil {
		return err
	}
	if err := googleuser.Revoke(account); err != nil {
		return err
	}
	if err := os.Remove(googleuser.AccountPath(homeDir, account.Address)); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Revoked the consent of %s and removed %s\n", account.Address, googleuser.AccountPath(homeDir, account.Address))
	return nil
}

func runGoogleUserShow(homeDir string, args []string, stdout, stderr io.Writer) error {
	fs, ok, err := googleUserFlags("show", args, stderr, func(*flag.FlagSet) {})
	if err != nil || !ok {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("host google-user show does not accept arguments")
	}
	accounts, err := googleuser.Accounts(homeDir)
	if err != nil {
		return err
	}
	if len(accounts) == 0 {
		fmt.Fprintln(stdout, "No Google account is logged in on this host.")
		return nil
	}
	for _, account := range accounts {
		fmt.Fprintf(stdout, "%s\n", account.Address)
		var scopes []string
		for _, scope := range account.Scopes {
			scopes = append(scopes, strings.TrimPrefix(scope, "https://www.googleapis.com/auth/"))
		}
		fmt.Fprintf(stdout, "  scopes: %s\n", strings.Join(scopes, " "))
		fmt.Fprintf(stdout, "  credential: %s\n", googleuser.AccountPath(homeDir, account.Address))
	}
	return nil
}
