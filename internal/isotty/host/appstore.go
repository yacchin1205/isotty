package host

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"time"

	"github.com/yazawa/isotty/internal/isotty/host/appstore"
)

func runAppStore(projectPath, projectHash, homeDir string, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New("host appstore requires a subcommand: enable, disable, add, remove, or show")
	}
	switch args[0] {
	case "enable":
		return runAppStoreEnable(projectPath, homeDir, args[1:], stdout, stderr)
	case "disable":
		return runAppStoreDisable(homeDir, args[1:], stdout, stderr)
	case "add":
		return runAppStoreAdd(projectPath, projectHash, homeDir, args[1:], stdout, stderr)
	case "remove":
		return runAppStoreRemove(projectPath, projectHash, homeDir, args[1:], stdout, stderr)
	case "show":
		return runAppStoreShow(projectPath, projectHash, homeDir, args[1:], stdout)
	default:
		return fmt.Errorf("unknown host appstore subcommand %q", args[0])
	}
}

// appstoreFlags parses the command's flags wherever they stand among its
// arguments, since `add com.example.app --profile client-a` reads as
// naturally as the other order, and returns the arguments. ok is false
// when only the help was asked for.
func appstoreFlags(fs *flag.FlagSet, args []string) (rest []string, ok bool, err error) {
	for {
		if err := fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil, false, nil
			}
			return nil, false, err
		}
		if fs.NArg() == 0 {
			return rest, true, nil
		}
		rest, args = append(rest, fs.Arg(0)), fs.Args()[1:]
	}
}

const appstoreEnableUsage = "isotty host appstore enable --key <AuthKey_XXXX.p8> --key-id <key id> [--profile <name>]"

// runAppStoreEnable takes an API key into a profile of the host. Nothing
// is kept until App Store Connect has taken the key.
func runAppStoreEnable(projectPath, homeDir string, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("host appstore enable", flag.ContinueOnError)
	fs.SetOutput(stderr)
	keyFile := fs.String("key", "", "the .p8 file App Store Connect gave for the key")
	keyID := fs.String("key-id", "", "the key's id, shown beside it in App Store Connect")
	profile := fs.String("profile", appstore.DefaultProfile, "the name the key goes by on this host")
	fs.Usage = func() {
		fmt.Fprint(stderr, "Usage: "+appstoreEnableUsage+`

Lets the VMs of this host read App Store Connect with the API key, each
for the apps named for its project with `+"`isotty host appstore add`"+`: their
versions, what each says is new, where a review stands and where an
uploaded build stands. It only reads. The key is an individual API key,
which reads what its user may.

The key goes by a profile's name. With one key there is nothing to name:
it is the profile "default", which add uses too. With several, of two
teams say, give each a name with --profile and name it again at add.
Running it again for a profile replaces that profile's key.

`+appstoreGuide)
	}
	rest, ok, err := appstoreFlags(fs, args)
	if err != nil || !ok {
		return err
	}
	if len(rest) != 0 || *keyFile == "" || *keyID == "" {
		return errors.New("usage: " + appstoreEnableUsage)
	}
	if err := appstore.ValidateProfile(*profile); err != nil {
		return err
	}
	data, err := appstore.ReadKeyFile(projectPath, *keyFile)
	if err != nil {
		return err
	}
	host := appstore.HostConfig{KeyID: *keyID, Key: data}
	key, err := host.NewKey()
	if err != nil {
		return fmt.Errorf("%s: %w", *keyFile, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if _, err := appstore.CountApps(ctx, appstore.NewAPI(key)); err != nil {
		fmt.Fprint(stderr, appstoreGuide)
		return fmt.Errorf("App Store Connect did not take the key, so nothing was changed: %w", err)
	}
	if err := appstore.SaveHostConfig(homeDir, *profile, host); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Enabled App Store Connect on this host with the key %s, as the profile %s\n", key.ID, *profile)
	fmt.Fprintf(stdout, "Name the apps of a project with `isotty host appstore add <bundle-id>%s` in it.\n", profileFlag(*profile))
	return nil
}

// profileFlag is the flag that names the profile, when it needs naming.
func profileFlag(profile string) string {
	if profile == appstore.DefaultProfile {
		return ""
	}
	return " --profile " + profile
}

func runAppStoreDisable(homeDir string, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("host appstore disable", flag.ContinueOnError)
	fs.SetOutput(stderr)
	profile := fs.String("profile", appstore.DefaultProfile, "the profile whose key to take off this host")
	rest, ok, err := appstoreFlags(fs, args)
	if err != nil || !ok {
		return err
	}
	if len(rest) != 0 {
		return errors.New("usage: isotty host appstore disable [--profile <name>]")
	}
	if err := appstore.RemoveKey(homeDir, *profile); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Disabled App Store Connect on this host for the profile %s. The key itself is left as it is in App Store Connect.\n", *profile)
	return nil
}

// appstoreGuide is how to get a key, in App Store Connect's own names.
const appstoreGuide = `Make an individual API key in App Store Connect
(https://appstoreconnect.apple.com):

  1. Your user profile > Individual API Key > Generate API Key. The
     button is there once an Admin of the team has given you the Generate
     Individual API Keys permission.
  2. Download API Key. It is offered once: Apple keeps no copy.
  --key-id is the Key ID shown there.

The key reads what you may: your role in the team and, when an Admin
limited you to certain apps, those apps. A team key, from Users and
Access > Integrations, is not taken: it reads every app of the team.

Keep the downloaded file out of the project directory, which is synced
into the VM.

`

// runAppStoreAdd names apps for the VM to read, and the profile whose key
// reads them. Each app is looked up with that key first, so that an app
// the key does not see is refused here and not at the VM's first read.
func runAppStoreAdd(projectPath, projectHash, homeDir string, args []string, stdout, stderr io.Writer) error {
	const usage = "usage: isotty host appstore add <bundle-id>... [--profile <name>] [--approve]"
	fs := flag.NewFlagSet("host appstore add", flag.ContinueOnError)
	fs.SetOutput(stderr)
	named := fs.String("profile", "", "the profile whose key reads the apps; \"default\" when the project names none yet")
	approve := fs.Bool("approve", false, "hand the VM what was told App Review for these apps without your review in `isotty review`")
	bundles, ok, err := appstoreFlags(fs, args)
	if err != nil || !ok {
		return err
	}
	for _, bundle := range bundles {
		if err := appstore.ValidateBundle(bundle); err != nil {
			return err
		}
	}
	cfg, err := appstore.LoadPin(homeDir, projectHash)
	if err != nil {
		return err
	}
	if len(bundles) == 0 {
		return errors.New(usage)
	}
	switch {
	case *named == "" && cfg.Profile == "":
		cfg.Profile = appstore.DefaultProfile
	case *named != "" && len(cfg.Apps) > 0 && *named != cfg.Profile:
		return fmt.Errorf("this project reads with the profile %s; one project reads with one profile, so `isotty host appstore remove` its apps first to switch", cfg.Profile)
	case *named != "":
		cfg.Profile = *named
	}
	key, err := appstore.LoadKey(homeDir, cfg.Profile)
	if err != nil {
		return err
	}
	api := appstore.NewAPI(key)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	for _, bundle := range bundles {
		if _, err := appstore.FindApp(ctx, api, bundle); err != nil {
			return fmt.Errorf("%s: %w", bundle, err)
		}
		before := cfg.Approves(bundle)
		cfg.Put(bundle)
		cfg.SetApproved(bundle, *approve)
		fmt.Fprintf(stdout, "Named %s\n", bundle)
		switch {
		case *approve:
			fmt.Fprintf(stdout, "The VM reads what was told App Review for %s without your review\n", bundle)
		case before:
			fmt.Fprintf(stdout, "What was told App Review for %s was read without your review, and it is named without --approve now: it waits for your review\n", bundle)
		}
	}
	if err := appstore.Save(projectPath, projectHash, homeDir, cfg); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "The VM may read, with the profile %s:\n", cfg.Profile)
	printApps(stdout, cfg)
	fmt.Fprintln(stdout, "Run `isotty up` to install the client in the VM.")
	return nil
}

func runAppStoreRemove(projectPath, projectHash, homeDir string, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("host appstore remove", flag.ContinueOnError)
	fs.SetOutput(stderr)
	bundles, ok, err := appstoreFlags(fs, args)
	if err != nil || !ok {
		return err
	}
	if len(bundles) == 0 {
		return errors.New("usage: isotty host appstore remove <bundle-id>...")
	}
	cfg, err := appstore.LoadPin(homeDir, projectHash)
	if err != nil {
		return err
	}
	// Every app is checked before any is removed: nothing is said done
	// that a later one's refusal leaves undone.
	for _, bundle := range bundles {
		if !cfg.Has(bundle) {
			return fmt.Errorf("%s is not named for this project", bundle)
		}
	}
	for _, bundle := range bundles {
		cfg.Delete(bundle)
		fmt.Fprintf(stdout, "Removed %s\n", bundle)
	}
	if err := appstore.Save(projectPath, projectHash, homeDir, cfg); err != nil {
		return err
	}
	fmt.Fprintln(stdout, "Run `isotty up` for the change to take effect.")
	if len(cfg.Apps) == 0 {
		fmt.Fprintln(stdout, "No app is named for this project any more.")
	}
	return nil
}

// runAppStoreShow tells what the project may read and with which key, and
// the profiles of the host for a project that names none yet.
func runAppStoreShow(projectPath, projectHash, homeDir string, args []string, stdout io.Writer) error {
	if len(args) != 0 {
		return errors.New("host appstore show does not accept arguments")
	}
	cfg, err := appstore.LoadPinned(projectPath, projectHash, homeDir)
	if err != nil {
		return err
	}
	if cfg != nil {
		fmt.Fprintf(stdout, "profile: %s\n", cfg.Profile)
		key, err := appstore.LoadKey(homeDir, cfg.Profile)
		switch {
		case errors.Is(err, appstore.ErrNotEnabled):
			fmt.Fprintln(stdout, "key: none; "+err.Error())
		case err != nil:
			return err
		default:
			fmt.Fprintf(stdout, "key: %s\n", key.ID)
		}
		fmt.Fprintln(stdout, "apps:")
		printApps(stdout, *cfg)
		fmt.Fprintln(stdout, "review: of what was told App Review; the other reads wait for none")
		fmt.Fprintf(stdout, "pinned: %s\n", appstore.PinPath(homeDir, projectHash))
		return nil
	}
	fmt.Fprintln(stdout, "No app is named for this project.")
	profiles, err := appstore.Profiles(homeDir)
	if err != nil {
		return err
	}
	if len(profiles) == 0 {
		fmt.Fprintln(stdout, "App Store Connect is not enabled on this host.")
		return nil
	}
	fmt.Fprintln(stdout, "profiles of this host:")
	for _, profile := range profiles {
		key, err := appstore.LoadKey(homeDir, profile)
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "  %s  key %s\n", profile, key.ID)
	}
	return nil
}

func printApps(w io.Writer, cfg appstore.ProjectConfig) {
	for _, bundle := range cfg.Apps {
		review := "what was told App Review waits for `isotty review`"
		if cfg.Approves(bundle) {
			review = "what was told App Review is read without your review"
		}
		fmt.Fprintf(w, "  %s  (%s)\n", bundle, review)
	}
}
