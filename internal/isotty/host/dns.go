package host

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/yazawa/isotty/internal/isotty/host/dns"
	"github.com/yazawa/isotty/internal/isotty/host/pin"
)

// LoadDNSProjectConfig returns the synced project config once it has been
// checked against the pin this host recorded at `isotty host dns add`, or
// nil when the project has no pinned name.
func LoadDNSProjectConfig(projectPath, projectHash, homeDir string) (*dns.ProjectConfig, error) {
	synced, enabled, err := dns.LoadProjectConfig(projectPath)
	if err != nil {
		return nil, err
	}
	if !enabled {
		return nil, nil
	}
	cfg, err := dns.VerifyPinned(homeDir, projectHash, synced)
	if err != nil {
		return nil, err
	}
	return &cfg, nil
}

func runDNS(projectPath, projectHash, homeDir string, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New("host dns requires a subcommand: add, remove, or show")
	}
	switch args[0] {
	case "add":
		return runDNSAdd(projectPath, projectHash, homeDir, args[1:], stdout, stderr)
	case "remove":
		return runDNSRemove(projectPath, projectHash, homeDir, args[1:], stdout, stderr)
	case "show":
		return runDNSShow(projectPath, projectHash, homeDir, args[1:], stdout, stderr)
	default:
		return fmt.Errorf("unknown host dns subcommand %q", args[0])
	}
}

// loadDNSPin returns what this host has accepted so far. add and remove
// build on the pin, not on the synced file, which the VM may have edited.
func loadDNSPin(homeDir, projectHash string) (dns.ProjectConfig, error) {
	var pinned dns.ProjectConfig
	if _, err := pin.Load(homeDir, projectHash, dns.PinKind, &pinned); err != nil {
		return dns.ProjectConfig{}, err
	}
	return pinned, nil
}

// saveDNS writes the synced file and the pin together; an empty list is no
// config at all. The profile the host keeps for Route 53 stays: the
// records the VM created are still read back with it.
func saveDNS(projectPath, projectHash, homeDir string, cfg dns.ProjectConfig) error {
	if len(cfg.Zones) == 0 {
		if err := dns.RemoveProjectConfig(projectPath); err != nil {
			return err
		}
		return pin.Remove(homeDir, projectHash, dns.PinKind)
	}
	if err := dns.SaveProjectConfig(projectPath, cfg); err != nil {
		return err
	}
	return pin.Save(homeDir, projectHash, dns.PinKind, cfg)
}

const dnsAddUsage = `Usage: isotty host dns add --project <id> --name <record name>... [--managed-zone <name>]
       isotty host dns add --provider route53 --name <record name>... [--profile <name>] [--hosted-zone <id>]

Lets the VM create, change and delete the DNS records at each name and at
every name under it, and see no other record of the zone.

Cloud DNS, the provider when none is named: --project is the Google Cloud
project of the zones, reached with the host's gcloud login.

Route 53 (--provider route53): reached with the host's aws CLI, under
--profile when given and the CLI's default otherwise; the profile is kept
for the project until another is named. The identity needs
route53:ListHostedZones, and route53:ListResourceRecordSets and
route53:ChangeResourceRecordSets on the zones. Records are the ordinary
ones: an alias and a record of a routing policy are shown and not changed.

The zone of a name is the one whose domain is the longest suffix of it, so
it need not be named. When two serve the same domain, a public and a
private one, name the one meant with --managed-zone, by its name, or
--hosted-zone, by its id (Z0123456789ABC, not the domain). A project's
names are at one provider.
`

// runDNSAdd pins names in the zones of the project's provider. The zone
// of each name is the one serving it, found with the host's login at the
// provider; --managed-zone or --hosted-zone names it when two zones serve
// the same domain.
func runDNSAdd(projectPath, projectHash, homeDir string, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("host dns add", flag.ContinueOnError)
	fs.SetOutput(stderr)
	provider := fs.String("provider", "", "clouddns or route53; the project's when it has names, clouddns otherwise")
	project := fs.String("project", "", "Google Cloud project of the managed zones (Cloud DNS)")
	managedZone := fs.String("managed-zone", "", "managed zone to use when more than one serves the name (Cloud DNS)")
	profile := fs.String("profile", "", "aws CLI profile to reach Route 53 with; the one kept for the project, or the CLI's default, when omitted")
	hostedZone := fs.String("hosted-zone", "", "id of the hosted zone to use when more than one serves the name, such as Z0123456789ABC, not its domain (Route 53)")
	var names specs
	fs.Var(&names, "name", "record name the VM may change, with everything under it (repeatable)")
	fs.Usage = func() { fmt.Fprint(stderr, dnsAddUsage) }
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("host dns add does not accept arguments")
	}
	cfg, err := loadDNSPin(homeDir, projectHash)
	if err != nil {
		return err
	}
	switch {
	case *provider == "" && cfg.Provider != "":
		*provider = cfg.Provider
	case *provider == "":
		*provider = dns.ProviderCloudDNS
	case cfg.Provider != "" && *provider != cfg.Provider:
		return fmt.Errorf("this project's names are at %s; a project's names are at one provider, so `isotty host dns remove` them first to move to %s", cfg.Provider, *provider)
	}
	if len(names) == 0 {
		return errors.New("host dns add requires at least one --name; see `isotty host dns add --help`")
	}
	for _, name := range names {
		if err := dns.ValidateName(name); err != nil {
			return err
		}
	}
	cfg.Provider = *provider
	var zones []dns.ManagedZone
	var zoneOf func(dns.ManagedZone) dns.Zone
	chosen := *managedZone
	switch *provider {
	case dns.ProviderCloudDNS:
		if *project == "" || *profile != "" || *hostedZone != "" {
			return errors.New("host dns add for Cloud DNS requires --project, and takes --managed-zone but neither --profile nor --hosted-zone")
		}
		if zones, err = dns.NewClient().ManagedZones(*project); err != nil {
			return fmt.Errorf("project %s: %w", *project, err)
		}
		zoneOf = func(zone dns.ManagedZone) dns.Zone { return dns.Zone{Project: *project, ManagedZone: zone.Name} }
	case dns.ProviderRoute53:
		if *project != "" || *managedZone != "" {
			return errors.New("host dns add for Route 53 takes --profile and --hosted-zone, but neither --project nor --managed-zone")
		}
		host, err := dns.LoadHostConfig(homeDir, projectHash)
		if err != nil {
			return err
		}
		if *profile != "" {
			host.Profile = *profile
		}
		if zones, err = dns.NewRoute53(host.Profile).HostedZones(); err != nil {
			return err
		}
		where := "the aws CLI's default profile"
		if host.Profile != "" {
			where = "the aws profile " + host.Profile
		}
		fmt.Fprintf(stdout, "Route 53 is reached with %s\n", where)
		// The profile is kept once it has reached Route 53.
		if err := dns.SaveHostConfig(homeDir, projectHash, host); err != nil {
			return err
		}
		zoneOf = func(zone dns.ManagedZone) dns.Zone { return dns.Zone{HostedZone: zone.Name} }
		chosen = *hostedZone
	default:
		return fmt.Errorf("provider %q is not supported; %s and %s are", *provider, dns.ProviderCloudDNS, dns.ProviderRoute53)
	}
	for _, name := range names {
		found, err := dns.ChooseZone(zones, name, chosen)
		if err != nil {
			return err
		}
		zone := zoneOf(found)
		zone.Names = []string{name}
		cfg.Put(zone)
		fmt.Fprintf(stdout, "Pinned %s and the names under it in %s (%s)\n", name, zone.ID(), found.DNSName)
	}
	if err := dns.ValidateProjectConfig(cfg); err != nil {
		return err
	}
	if err := saveDNS(projectPath, projectHash, homeDir, cfg); err != nil {
		return err
	}
	fmt.Fprintln(stdout, "Run `isotty up` to install the client in the VM.")
	return nil
}

func runDNSRemove(projectPath, projectHash, homeDir string, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("host dns remove", flag.ContinueOnError)
	fs.SetOutput(stderr)
	name := fs.String("name", "", "pinned record name to remove")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 || *name == "" {
		return errors.New("host dns remove requires --name <record name> and no arguments")
	}
	cfg, err := loadDNSPin(homeDir, projectHash)
	if err != nil {
		return err
	}
	if !cfg.Delete(*name) {
		return fmt.Errorf("name %s is not pinned for this project", *name)
	}
	if err := saveDNS(projectPath, projectHash, homeDir, cfg); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Removed %s\n", *name)
	if len(cfg.Zones) == 0 {
		fmt.Fprintln(stdout, "No name is pinned for this project any more.")
	}
	return nil
}

// runDNSShow prints the agreement and the records the VM created that
// still exist, read back from the zones.
func runDNSShow(projectPath, projectHash, homeDir string, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("host dns show", flag.ContinueOnError)
	fs.SetOutput(stderr)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("host dns show does not accept arguments")
	}
	cfg, err := LoadDNSProjectConfig(projectPath, projectHash, homeDir)
	if err != nil {
		return err
	}
	tracked, err := dns.LoadTracked(homeDir, projectHash)
	if err != nil {
		return err
	}
	host, err := dns.LoadHostConfig(homeDir, projectHash)
	if err != nil {
		return err
	}
	if cfg == nil && len(tracked) == 0 {
		fmt.Fprintln(stdout, "No name is pinned for this project.")
		return nil
	}
	if cfg != nil {
		fmt.Fprintf(stdout, "provider: %s\nzones:\n", cfg.Provider)
		for _, zone := range cfg.Zones {
			fmt.Fprintf(stdout, "  %s: %s\n", zone.ID(), strings.Join(zone.Names, ", "))
		}
		if cfg.Provider == dns.ProviderRoute53 {
			profile := host.Profile
			if profile == "" {
				profile = "(the aws CLI's default in the environment the isotty daemon runs in)"
			}
			fmt.Fprintf(stdout, "profile: %s\n", profile)
		}
		fmt.Fprintf(stdout, "pinned: %s\n", pin.Path(homeDir, projectHash, dns.PinKind))
	}
	if len(tracked) == 0 {
		return nil
	}
	remaining, err := dns.Remaining(func(provider string) (dns.Provider, error) { return dns.NewProvider(provider, host) }, tracked)
	if err != nil {
		return err
	}
	if len(remaining) == 0 {
		fmt.Fprintln(stdout, "No record the VM created is left.")
		return nil
	}
	fmt.Fprintln(stdout, "records the VM created that still exist:")
	for _, record := range remaining {
		fmt.Fprintf(stdout, "  %s %s %d %s\n", record.Type, record.Name, record.TTL, strings.Join(record.Rrdatas, " "))
	}
	return nil
}
