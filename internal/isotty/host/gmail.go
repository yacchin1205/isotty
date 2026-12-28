package host

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"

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
		fs.BoolVar(&draft, "draft", false, "let the VM write reply drafts in the threads under these labels; it never sends")
		fs.BoolVar(&approve, "approve", false, "hand the VM the threads under these labels without your review in `isotty review`")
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
	if len(labels) == 0 {
		return errors.New("name at least one label with --label <label>; --draft and --approve are of the labels named")
	}
	entry, _ := cfg.Find(address)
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
	entry.Account = address
	// What the command says is all that holds of the labels it names: one
	// pinned again without a flag it had before has it no longer.
	for _, label := range labels {
		approved, drafts := entry.Approved.Has(label), entry.Drafts.Has(label)
		entry.Put(label)
		entry.Approved.Set(label, approve)
		entry.Drafts.Set(label, draft)
		fmt.Fprintf(stdout, "Pinned %s of %s\n", label, address)
		switch {
		case approve:
			fmt.Fprintf(stdout, "The VM reads %s of %s without your review\n", label, address)
		case approved:
			fmt.Fprintf(stdout, "%s of %s was read without your review, and is pinned without --approve now: its reads wait for your review\n", label, address)
		}
		switch {
		case draft:
			fmt.Fprintf(stdout, "The VM may write reply drafts in the threads under %s of %s\n", label, address)
		case drafts:
			fmt.Fprintf(stdout, "%s of %s took reply drafts, and is pinned without --draft now: it takes none\n", label, address)
		}
	}
	cfg.Put(entry)
	if err := gmail.Save(projectPath, projectHash, homeDir, cfg); err != nil {
		return err
	}
	printGmail(stdout, cfg)
	fmt.Fprintln(stdout, "Run `isotty up` to install the client in the VM.")
	return nil
}

func runGmailRemove(projectPath, projectHash, homeDir string, args []string, stdout, stderr io.Writer) error {
	var labels specs
	var address string
	fs, ok, err := gmailFlags("remove", args, stderr, func(fs *flag.FlagSet) {
		fs.StringVar(&address, "account", "", "the account to remove from, needed when several are pinned; alone, the account itself is removed")
		fs.Var(&labels, "label", "a pinned label to remove (repeatable)")
	})
	if err != nil || !ok {
		return err
	}
	whole := address != "" && len(labels) == 0
	if fs.NArg() != 0 || len(labels) == 0 && !whole {
		return errors.New("name at least one label with --label <label>, or an account alone with --account <address>")
	}
	cfg, err := gmail.LoadPin(homeDir, projectHash)
	if err != nil {
		return err
	}
	if len(cfg.Accounts) == 0 {
		return errors.New("no Gmail label is pinned for this project")
	}
	if address == "" {
		if len(cfg.Accounts) > 1 {
			return fmt.Errorf("several accounts are pinned for this project; name one with --account: %s", strings.Join(cfg.Addresses(), ", "))
		}
		address = cfg.Accounts[0].Account
	}
	entry, pinned := cfg.Find(address)
	if !pinned {
		return fmt.Errorf("the account %s is not pinned for this project", address)
	}
	// Every label is checked before any is removed: nothing is said done
	// that a later one's refusal leaves undone.
	for _, label := range labels {
		if !slices.Contains(entry.Labels, label) {
			return fmt.Errorf("label %s of %s is not pinned for this project", label, address)
		}
	}
	for _, label := range labels {
		entry.Delete(label)
		fmt.Fprintf(stdout, "Removed %s of %s\n", label, address)
	}
	if whole {
		entry.Labels = nil
		fmt.Fprintf(stdout, "Removed %s\n", address)
	}
	cfg.Put(entry)
	if err := gmail.Save(projectPath, projectHash, homeDir, cfg); err != nil {
		return err
	}
	fmt.Fprintln(stdout, "Run `isotty up` for the change to take effect.")
	if len(cfg.Accounts) == 0 {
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
	for _, address := range cfg.Addresses() {
		fmt.Fprintf(stdout, "credential: %s\n", googleuser.AccountPath(homeDir, address))
	}
	fmt.Fprintf(stdout, "salt: %s\n", gmail.SaltPath(homeDir, projectHash))
	fmt.Fprintf(stdout, "hidden words: %s\n", review.HiddenPath(homeDir, projectHash))
	return nil
}

func printGmail(w io.Writer, cfg gmail.ProjectConfig) {
	for _, account := range cfg.Accounts {
		fmt.Fprintf(w, "account: %s\n", account.Account)
		fmt.Fprintln(w, "  labels:")
		for _, label := range account.Labels {
			review, drafts := "every read waits for `isotty review`", "no drafts"
			if account.Approved.Has(label) {
				review = "read without your review"
			}
			if account.Drafts.Has(label) {
				drafts = "reply drafts allowed"
			}
			fmt.Fprintf(w, "    %s  (%s; %s)\n", label, review, drafts)
		}
	}
}
