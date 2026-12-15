package dns

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/yazawa/isotty/internal/isotty/host/aws"
	"sigs.k8s.io/yaml"
)

// HostConfig is what the host alone holds of the project's DNS: the aws
// CLI profile Route 53 is reached with, the CLI's own default when none
// is named. It is not synced, as the AWS relay's profile is not: a
// profile is the name of a credential on this host.
type HostConfig struct {
	Profile string `json:"profile,omitempty"`
}

var profilePattern = regexp.MustCompile(`^[A-Za-z0-9_.@+=-]+$`)

func HostConfigPath(homeDir, projectHash string) string {
	return filepath.Join(homeDir, "projects", projectHash+".dns-host.yaml")
}

func LoadHostConfig(homeDir, projectHash string) (HostConfig, error) {
	path := HostConfigPath(homeDir, projectHash)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return HostConfig{}, nil
		}
		return HostConfig{}, fmt.Errorf("read %s: %w", path, err)
	}
	var cfg HostConfig
	if err := yaml.UnmarshalStrict(data, &cfg); err != nil {
		return HostConfig{}, fmt.Errorf("parse %s: %w", path, err)
	}
	return cfg, nil
}

func SaveHostConfig(homeDir, projectHash string, cfg HostConfig) error {
	if cfg.Profile != "" && !profilePattern.MatchString(cfg.Profile) {
		return fmt.Errorf("invalid profile %q", cfg.Profile)
	}
	data, err := yaml.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("marshal dns host config: %w", err)
	}
	path := HostConfigPath(homeDir, projectHash)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create %s: %w", filepath.Dir(path), err)
	}
	return os.WriteFile(path, data, 0o644)
}

// NewProvider returns the client of the provider, with what the host
// holds for it.
func NewProvider(provider string, host HostConfig) (Provider, error) {
	switch provider {
	case ProviderCloudDNS:
		return NewClient(), nil
	case ProviderRoute53:
		return NewRoute53(host.Profile), nil
	}
	return nil, fmt.Errorf("provider %q is not supported", provider)
}

// Route53 reaches Route 53 with the host's aws CLI under a profile, as the
// AWS relay reaches STS: the human's profiles, SSO among them, work as
// they do in the human's shell, and no key is kept for it.
type Route53 struct {
	profile string
	run     func(profile string, args ...string) ([]byte, error)
}

func NewRoute53(profile string) *Route53 {
	return &Route53{profile: profile, run: aws.CLI}
}

func (r *Route53) call(out any, args ...string) error {
	data, err := r.run(r.profile, append([]string{"route53"}, append(args, "--output", "json")...)...)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("parse aws route53 %s output: %w", args[0], err)
	}
	return nil
}

// HostedZones lists the account's zones; it is how `host dns add` checks
// that the profile reaches Route 53 and finds the zone that serves a name.
// The zone's Name is its id.
func (r *Route53) HostedZones() ([]ManagedZone, error) {
	var payload struct {
		HostedZones []struct {
			ID     string `json:"Id"`
			Name   string `json:"Name"`
			Config struct {
				PrivateZone bool `json:"PrivateZone"`
			} `json:"Config"`
		} `json:"HostedZones"`
	}
	if err := r.call(&payload, "list-hosted-zones"); err != nil {
		return nil, err
	}
	zones := make([]ManagedZone, len(payload.HostedZones))
	for i, zone := range payload.HostedZones {
		visibility := "public"
		if zone.Config.PrivateZone {
			visibility = "private"
		}
		zones[i] = ManagedZone{Name: strings.TrimPrefix(zone.ID, "/hostedzone/"), DNSName: recordName(zone.Name), Visibility: visibility}
	}
	return zones, nil
}

var octalEscape = regexp.MustCompile(`\\[0-7]{3}`)

// recordName is a name as Route 53 answers it, with a trailing dot and
// \052 for the * of a wildcard, as the pin and the audit log spell it.
func recordName(name string) string {
	return Normalize(octalEscape.ReplaceAllStringFunc(name, func(escape string) string {
		code, _ := strconv.ParseUint(escape[1:], 8, 8)
		return string(rune(code))
	}))
}

type route53RecordSet struct {
	Name            string               `json:"Name"`
	Type            string               `json:"Type"`
	TTL             int                  `json:"TTL,omitempty"`
	ResourceRecords []route53RecordValue `json:"ResourceRecords,omitempty"`
	AliasTarget     *route53AliasTarget  `json:"AliasTarget,omitempty"`
	SetIdentifier   string               `json:"SetIdentifier,omitempty"`
}

type route53RecordValue struct {
	Value string `json:"Value"`
}

type route53AliasTarget struct {
	DNSName string `json:"DNSName"`
}

// List returns the zone's record sets whose name is name or under it. Route
// 53 lists a zone from a name on, not under one, so the zone is read whole,
// as Cloud DNS's is. An alias, and a record of a routing policy, of which a
// name and type can have several, are shown as what they are and are not
// the relay's to change.
func (r *Route53) List(zone Zone, name string) ([]Record, error) {
	name = Normalize(name)
	var payload struct {
		ResourceRecordSets []route53RecordSet `json:"ResourceRecordSets"`
	}
	if err := r.call(&payload, "list-resource-record-sets", "--hosted-zone-id", zone.HostedZone); err != nil {
		return nil, err
	}
	var records []Record
	for _, set := range payload.ResourceRecordSets {
		record := Record{Name: recordName(set.Name), Type: set.Type, TTL: set.TTL, Rrdatas: []string{}}
		if record.Name != name && !strings.HasSuffix(record.Name, "."+name) {
			continue
		}
		for _, value := range set.ResourceRecords {
			record.Rrdatas = append(record.Rrdatas, value.Value)
		}
		switch {
		case set.AliasTarget != nil:
			record.Unmanaged = "an alias to " + Normalize(set.AliasTarget.DNSName)
		case set.SetIdentifier != "":
			record.Unmanaged = "a record of a routing policy (" + set.SetIdentifier + ")"
		}
		records = append(records, record)
	}
	return records, nil
}

// Change applies deletions and additions as one change batch, which Route
// 53 applies whole or not at all, and returns its status, `pending` or
// `insync`.
func (r *Route53) Change(zone Zone, deletions, additions []Record) (string, error) {
	type change struct {
		Action            string           `json:"Action"`
		ResourceRecordSet route53RecordSet `json:"ResourceRecordSet"`
	}
	var changes []change
	add := func(action string, records []Record) {
		for _, record := range records {
			set := route53RecordSet{Name: record.Name + ".", Type: record.Type, TTL: record.TTL}
			for _, value := range record.Rrdatas {
				set.ResourceRecords = append(set.ResourceRecords, route53RecordValue{Value: value})
			}
			changes = append(changes, change{Action: action, ResourceRecordSet: set})
		}
	}
	add("DELETE", deletions)
	add("CREATE", additions)
	batch, err := json.Marshal(map[string]any{"Changes": changes})
	if err != nil {
		return "", err
	}
	var payload struct {
		ChangeInfo struct {
			Status string `json:"Status"`
		} `json:"ChangeInfo"`
	}
	if err := r.call(&payload, "change-resource-record-sets", "--hosted-zone-id", zone.HostedZone, "--change-batch", string(batch)); err != nil {
		return "", err
	}
	return strings.ToLower(payload.ChangeInfo.Status), nil
}
