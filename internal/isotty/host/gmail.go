package host

import (
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/yazawa/isotty/internal/isotty/host/gmail"
	"github.com/yazawa/isotty/internal/isotty/host/googleuser"
	"github.com/yazawa/isotty/internal/isotty/host/review"
)

func runGmail(projectPath, projectHash, homeDir string, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New("host gmail requires a subcommand: add, remove, clear, or show")
	}
	switch args[0] {
	case "add":
		return runGmailAdd(projectPath, projectHash, homeDir, args[1:], stdout, stderr)
	case "remove":
		return runGmailRemove(projectPath, projectHash, homeDir, args[1:], stdout, stderr)
	case "clear":
		return runGmailClear(projectPath, projectHash, homeDir, args[1:], stdout, stderr)
	case "show":
		return runGmailShow(projectPath, projectHash, homeDir, args[1:], stdout, stderr)
	default:
		return fmt.Errorf("unknown host gmail subcommand %q", args[0])
	}
}

func gmailFlags(name string, args []string, stderr io.Writer, define func(*flag.FlagSet)) (*flag.FlagSet, bool, error) {
	fs := flag.NewFlagSet("host gmail "+name, flag.ContinueOnError)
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

func runGmailAdd(projectPath, projectHash, homeDir string, args []string, stdout, stderr io.Writer) error {
	var labels specs
	var address string
	var draft, approve bool
	fs, ok, err := gmailFlags("add", args, stderr, func(fs *flag.FlagSet) {
		fs.StringVar(&address, "account", "", "the address `isotty host google-user login` printed")
		fs.Var(&labels, "label", "a label whose threads the VM may read, as Gmail shows it (repeatable)")
		fs.BoolVar(&draft, "draft", false, "let the VM write reply drafts in those threads; it never sends")
		fs.BoolVar(&approve, "approve", false, "hand the VM what it reads without your review in `isotty review`")
	})
	if err != nil || !ok {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("host gmail add does not accept arguments")
	}
	if address == "" {
		return errors.New("name the account with --account <address>")
	}
	for _, label := range labels {
		if err := gmail.ValidateLabel(label); err != nil {
			return fmt.Errorf("--label: %w", err)
		}
	}
	cfg, err := gmail.LoadPin(homeDir, projectHash)
	if err != nil {
		return err
	}
	if cfg.Account != "" && cfg.Account != address {
		return fmt.Errorf("this project reads %s; one project reads one account, so run `isotty host gmail clear` first to switch", cfg.Account)
	}
	if len(labels) == 0 && (len(cfg.Labels) == 0 || !draft && !approve) {
		return errors.New("name at least one label with --label <label>, or --draft or --approve once labels are pinned")
	}
	account, err := googleuser.LoadAccount(homeDir, address)
	if err != nil {
		return err
	}
	if !account.Has(gmail.Scopes) {
		fmt.Fprintf(stdout, "The consent of %s does not cover Gmail yet; asking for it.\n", address)
		if account, err = googleuser.Extend(account, gmail.Scopes, browserConsent(stdout)); err != nil {
			return err
		}
		if err := googleuser.SaveAccount(homeDir, account); err != nil {
			return err
		}
	}
	if err := gmail.Check(account, labels); err != nil {
		return err
	}
	cfg.Account = address
	for _, label := range labels {
		cfg.Put(label)
		fmt.Fprintf(stdout, "Pinned %s\n", label)
	}
	if draft && !cfg.Draft {
		cfg.Draft = true
		fmt.Fprintln(stdout, "Allowed reply drafts")
	}
	if approve && !cfg.Approve {
		cfg.Approve = true
		fmt.Fprintln(stdout, "The VM reads without your review from now on")
	}
	if err := gmail.Save(projectPath, projectHash, homeDir, cfg); err != nil {
		return err
	}
	printGmail(stdout, cfg)
	fmt.Fprintln(stdout, "Run `isotty up` to install the client in the VM.")
	return nil
}

func runGmailRemove(projectPath, projectHash, homeDir string, args []string, stdout, stderr io.Writer) error {
	var labels specs
	var draft, approve bool
	fs, ok, err := gmailFlags("remove", args, stderr, func(fs *flag.FlagSet) {
		fs.Var(&labels, "label", "a pinned label to remove (repeatable)")
		fs.BoolVar(&draft, "draft", false, "stop letting the VM write drafts")
		fs.BoolVar(&approve, "approve", false, "have every read wait for your review again")
	})
	if err != nil || !ok {
		return err
	}
	if fs.NArg() != 0 || len(labels) == 0 && !draft && !approve {
		return errors.New("name at least one label with --label <label>, or --draft or --approve")
	}
	cfg, err := gmail.LoadPin(homeDir, projectHash)
	if err != nil {
		return err
	}
	for _, label := range labels {
		if !cfg.Delete(label) {
			return fmt.Errorf("label %s is not pinned for this project", label)
		}
		fmt.Fprintf(stdout, "Removed %s\n", label)
	}
	if draft {
		if !cfg.Draft {
			return errors.New("drafts are not allowed for this project")
		}
		cfg.Draft = false
		fmt.Fprintln(stdout, "Stopped reply drafts")
	}
	if approve {
		if !cfg.Approve {
			return errors.New("reads already wait for your review in this project")
		}
		cfg.Approve = false
		fmt.Fprintln(stdout, "Every read waits for your review from now on")
	}
	if err := gmail.Save(projectPath, projectHash, homeDir, cfg); err != nil {
		return err
	}
	if len(cfg.Labels) == 0 {
		fmt.Fprintln(stdout, "No label is pinned any more; the VM reads no Gmail.")
		return nil
	}
	printGmail(stdout, cfg)
	return nil
}

func runGmailClear(projectPath, projectHash, homeDir string, args []string, stdout, stderr io.Writer) error {
	fs, ok, err := gmailFlags("clear", args, stderr, func(*flag.FlagSet) {})
	if err != nil || !ok {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("host gmail clear does not accept arguments")
	}
	if err := gmail.Save(projectPath, projectHash, homeDir, gmail.ProjectConfig{}); err != nil {
		return err
	}
	fmt.Fprintln(stdout, "No label is pinned any more; the VM reads no Gmail.")
	return nil
}

func runGmailShow(projectPath, projectHash, homeDir string, args []string, stdout, stderr io.Writer) error {
	fs, ok, err := gmailFlags("show", args, stderr, func(*flag.FlagSet) {})
	if err != nil || !ok {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("host gmail show does not accept arguments")
	}
	cfg, err := gmail.LoadPinned(projectPath, projectHash, homeDir)
	if err != nil {
		return err
	}
	if cfg == nil {
		fmt.Fprintln(stdout, "No Gmail label is pinned for this project.")
		return nil
	}
	printGmail(stdout, *cfg)
	fmt.Fprintf(stdout, "pinned: %s\n", gmail.PinPath(homeDir, projectHash))
	fmt.Fprintf(stdout, "credential: %s\n", googleuser.AccountPath(homeDir, cfg.Account))
	fmt.Fprintf(stdout, "salt: %s\n", gmail.SaltPath(homeDir, projectHash))
	fmt.Fprintf(stdout, "hidden words: %s\n", review.HiddenPath(homeDir, projectHash))
	return nil
}

func printGmail(w io.Writer, cfg gmail.ProjectConfig) {
	fmt.Fprintf(w, "account: %s\n", cfg.Account)
	fmt.Fprintln(w, "labels:")
	for _, label := range cfg.Labels {
		fmt.Fprintf(w, "  %s\n", label)
	}
	fmt.Fprintf(w, "drafts: %t\n", cfg.Draft)
	if cfg.Approve {
		fmt.Fprintln(w, "review: none; the VM reads without it")
	} else {
		fmt.Fprintln(w, "review: every read waits for `isotty review`")
	}
}
