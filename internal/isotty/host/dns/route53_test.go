package dns

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/yazawa/isotty/internal/isotty/host/pin"
)

// fakeRoute53 stands in for the host's aws CLI on Route 53. It holds one
// hosted zone's record sets and changes them as Route 53 does: a change
// batch is applied whole or not at all, a DELETE must name the record set
// as it is, and a CREATE must not find one there.
type fakeRoute53 struct {
	t       *testing.T
	sets    []route53RecordSet
	calls   [][]string
	profile string
}

func (f *fakeRoute53) client(profile string) *Route53 {
	return &Route53{profile: profile, run: f.run}
}

func (f *fakeRoute53) run(profile string, args ...string) ([]byte, error) {
	f.calls = append(f.calls, args)
	f.profile = profile
	if args[0] != "route53" || !slices.Equal(args[len(args)-2:], []string{"--output", "json"}) {
		f.t.Fatalf("aws %v", args)
	}
	switch args[1] {
	case "list-hosted-zones":
		return []byte(`{"HostedZones":[
			{"Id":"/hostedzone/ZPUBLIC","Name":"example.org.","Config":{"PrivateZone":false}},
			{"Id":"/hostedzone/ZPRIVATE","Name":"example.org.","Config":{"PrivateZone":true}},
			{"Id":"/hostedzone/ZLAB","Name":"lab.example.org.","Config":{"PrivateZone":false}}]}`), nil
	case "list-resource-record-sets":
		if !slices.Equal(args[2:4], []string{"--hosted-zone-id", "ZLAB"}) {
			return nil, errors.New("aws route53 list-resource-record-sets: exit status 254 An error occurred (NoSuchHostedZone)")
		}
		return json.Marshal(map[string]any{"ResourceRecordSets": f.sets})
	case "change-resource-record-sets":
		var batch struct {
			Changes []struct {
				Action            string
				ResourceRecordSet route53RecordSet
			}
		}
		if !slices.Equal(args[2:5], []string{"--hosted-zone-id", "ZLAB", "--change-batch"}) {
			f.t.Fatalf("aws %v", args)
		}
		if err := json.Unmarshal([]byte(args[5]), &batch); err != nil {
			f.t.Fatal(err)
		}
		sets := slices.Clone(f.sets)
		// Route 53 takes the * of a wildcard as it is written, and answers
		// it as \052.
		named := func(set route53RecordSet) route53RecordSet {
			set.Name = recordName(set.Name)
			return set
		}
		for _, change := range batch.Changes {
			want, _ := json.Marshal(named(change.ResourceRecordSet))
			at := slices.IndexFunc(sets, func(set route53RecordSet) bool {
				return recordName(set.Name) == recordName(change.ResourceRecordSet.Name) && set.Type == change.ResourceRecordSet.Type
			})
			switch change.Action {
			case "DELETE":
				if at < 0 {
					return nil, errors.New("aws route53 change-resource-record-sets: exit status 254 An error occurred (InvalidChangeBatch): it was not found")
				}
				if have, _ := json.Marshal(named(sets[at])); string(have) != string(want) {
					return nil, fmt.Errorf("aws route53 change-resource-record-sets: exit status 254 An error occurred (InvalidChangeBatch): the values provided do not match the current values (%s, not %s)", have, want)
				}
				sets = slices.Delete(sets, at, at+1)
			case "CREATE":
				if at >= 0 {
					return nil, errors.New("aws route53 change-resource-record-sets: exit status 254 An error occurred (InvalidChangeBatch): it already exists")
				}
				sets = append(sets, change.ResourceRecordSet)
			default:
				f.t.Fatalf("action %s", change.Action)
			}
		}
		f.sets = sets
		return []byte(`{"ChangeInfo":{"Id":"/change/C1","Status":"PENDING"}}`), nil
	}
	f.t.Fatalf("aws %v", args)
	return nil, nil
}

func route53Config() ProjectConfig {
	return ProjectConfig{Provider: ProviderRoute53, Zones: []Zone{{HostedZone: "ZLAB", Names: []string{"app.lab.example.org"}}}}
}

func newRoute53Gateway(t *testing.T) (*fakeRoute53, *httptest.Server, string, *[]ChangeEvent) {
	t.Helper()
	f := &fakeRoute53{t: t, sets: []route53RecordSet{
		{Name: "lab.example.org.", Type: "NS", TTL: 172800, ResourceRecords: []route53RecordValue{{Value: "ns-1.awsdns-01.org."}}},
		{Name: "other.lab.example.org.", Type: "A", TTL: 300, ResourceRecords: []route53RecordValue{{Value: "198.51.100.1"}}},
		{Name: "app.lab.example.org.", Type: "A", TTL: 300, ResourceRecords: []route53RecordValue{{Value: "203.0.113.10"}}},
		{Name: `\052.app.lab.example.org.`, Type: "CNAME", TTL: 60, ResourceRecords: []route53RecordValue{{Value: "app.lab.example.org."}}},
		{Name: "cdn.app.lab.example.org.", Type: "A", AliasTarget: &route53AliasTarget{DNSName: "d111111abcdef8.cloudfront.net."}},
		{Name: "blue.app.lab.example.org.", Type: "A", TTL: 60, SetIdentifier: "blue", ResourceRecords: []route53RecordValue{{Value: "203.0.113.20"}}},
	}}
	homeDir := t.TempDir()
	var events []ChangeEvent
	relay := NewRelay(route53Config(), f.client("work"), homeDir, "abc")
	gateway := httptest.NewServer(Handler(relay, func(event ChangeEvent) error {
		events = append(events, event)
		return nil
	}))
	t.Cleanup(gateway.Close)
	return f, gateway, homeDir, &events
}

func post(t *testing.T, url, body string) (int, string) {
	t.Helper()
	res, err := http.Post(url, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	data, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, string(data)
}

func get(t *testing.T, url string) (int, string) {
	t.Helper()
	res, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	data, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, string(data)
}

func TestRoute53HostedZones(t *testing.T) {
	f := &fakeRoute53{t: t}
	zones, err := f.client("work").HostedZones()
	if err != nil || len(zones) != 3 || zones[1] != (ManagedZone{Name: "ZPRIVATE", DNSName: "example.org", Visibility: "private"}) {
		t.Fatalf("HostedZones() = %+v, %v", zones, err)
	}
	if f.profile != "work" {
		t.Fatalf("the profile asked with = %q", f.profile)
	}
	// The zone of a name is the one whose domain is its longest suffix.
	if zone, err := ChooseZone(zones, "app.lab.example.org", ""); err != nil || zone.Name != "ZLAB" {
		t.Fatalf("ChooseZone = %+v, %v", zone, err)
	}
	if _, err := ChooseZone(zones, "www.example.org", ""); err == nil || !strings.Contains(err.Error(), "ZPUBLIC (public) and ZPRIVATE (private)") {
		t.Fatalf("ChooseZone of a name two zones serve = %v", err)
	}
	if zone, err := ChooseZone(zones, "www.example.org", "ZPRIVATE"); err != nil || zone.Name != "ZPRIVATE" {
		t.Fatalf("ChooseZone with the zone named = %+v, %v", zone, err)
	}
}

// The VM sees only the records under the pinned names, the wildcard among
// them by its own name, and an alias and a record of a routing policy as
// what they are.
func TestRoute53RelayListsOnlyThePinnedNames(t *testing.T) {
	_, gateway, _, _ := newRoute53Gateway(t)
	status, body := get(t, gateway.URL+"/list")
	var answer struct{ Records []Record }
	if err := json.Unmarshal([]byte(body), &answer); status != 200 || err != nil {
		t.Fatalf("list = %d %s (%v)", status, body, err)
	}
	var names []string
	for _, record := range answer.Records {
		names = append(names, record.Type+" "+record.Name)
	}
	if !slices.Equal(names, []string{"A app.lab.example.org", "CNAME *.app.lab.example.org", "A cdn.app.lab.example.org", "A blue.app.lab.example.org"}) {
		t.Fatalf("listed %q", names)
	}
	if got := answer.Records[2].Unmanaged; got != "an alias to d111111abcdef8.cloudfront.net" {
		t.Errorf("the alias is told as %q", got)
	}
	if got := answer.Records[3].Unmanaged; got != "a record of a routing policy (blue)" {
		t.Errorf("the weighted record is told as %q", got)
	}
	if status, body := get(t, gateway.URL+"/list?name=other.lab.example.org"); status != 403 || !strings.Contains(body, "outside what this project may change") {
		t.Fatalf("list outside the pin = %d %s", status, body)
	}
	if status, body := get(t, gateway.URL+"/status"); status != 200 || !strings.Contains(body, `"provider":"route53"`) || !strings.Contains(body, `"hosted_zone":"ZLAB"`) {
		t.Fatalf("status = %d %s", status, body)
	}
}

func TestRoute53RelaySetsAndDeletesWithinThePin(t *testing.T) {
	f, gateway, homeDir, events := newRoute53Gateway(t)

	// A new record is one CREATE, and is noted for cleanup.
	status, body := post(t, gateway.URL+"/set", `{"name":"api.app.lab.example.org","type":"txt","ttl":60,"rrdatas":["\"v=1\""]}`)
	if status != 200 || !strings.Contains(body, `"status":"pending"`) {
		t.Fatalf("set = %d %s", status, body)
	}
	last := f.calls[len(f.calls)-1]
	if batch := last[5]; strings.Contains(batch, "DELETE") || !strings.Contains(batch, `"Action":"CREATE"`) || !strings.Contains(batch, `"Name":"api.app.lab.example.org."`) || !strings.Contains(batch, `"Type":"TXT"`) {
		t.Fatalf("the change batch of a new record: %s", batch)
	}
	tracked, err := LoadTracked(homeDir, "abc")
	if err != nil || len(tracked) != 1 || tracked[0] != (Tracked{Provider: ProviderRoute53, HostedZone: "ZLAB", Name: "api.app.lab.example.org", Type: "TXT"}) {
		t.Fatalf("tracked = %+v, %v", tracked, err)
	}

	// A record that is there is replaced in one batch, the old one deleted
	// as it was; it was not the VM's creation, so it is not noted.
	status, body = post(t, gateway.URL+"/set", `{"name":"app.lab.example.org","type":"A","rrdatas":["203.0.113.11"]}`)
	if status != 200 {
		t.Fatalf("replace = %d %s", status, body)
	}
	batch := f.calls[len(f.calls)-1][5]
	if strings.Index(batch, `"Action":"DELETE"`) < 0 || strings.Index(batch, `"Action":"DELETE"`) > strings.Index(batch, `"Action":"CREATE"`) || !strings.Contains(batch, "203.0.113.10") || !strings.Contains(batch, "203.0.113.11") {
		t.Fatalf("the change batch of a replacement: %s", batch)
	}
	if tracked, _ := LoadTracked(homeDir, "abc"); len(tracked) != 1 {
		t.Fatalf("tracked after a replacement = %+v", tracked)
	}

	// The wildcard is addressed by its own name.
	if status, body := post(t, gateway.URL+"/delete", `{"name":"*.app.lab.example.org","type":"CNAME"}`); status != 200 {
		t.Fatalf("delete of the wildcard = %d %s", status, body)
	}
	if status, body := post(t, gateway.URL+"/delete", `{"name":"api.app.lab.example.org","type":"TXT"}`); status != 200 {
		t.Fatalf("delete = %d %s", status, body)
	}
	if tracked, _ := LoadTracked(homeDir, "abc"); len(tracked) != 0 {
		t.Fatalf("tracked after the delete = %+v", tracked)
	}

	want := []ChangeEvent{
		{Operation: "set", Zone: "ZLAB", Name: "api.app.lab.example.org", Type: "TXT", After: `60 "v=1"`, Result: "pending"},
		{Operation: "set", Zone: "ZLAB", Name: "app.lab.example.org", Type: "A", Before: "300 203.0.113.10", After: "300 203.0.113.11", Result: "pending"},
		{Operation: "delete", Zone: "ZLAB", Name: "*.app.lab.example.org", Type: "CNAME", Before: "60 app.lab.example.org.", Result: "pending"},
		{Operation: "delete", Zone: "ZLAB", Name: "api.app.lab.example.org", Type: "TXT", Before: `60 "v=1"`, Result: "pending"},
	}
	if !slices.Equal(*events, want) {
		t.Fatalf("events = %+v\nwant %+v", *events, want)
	}
}

// What is outside the pin is refused before the aws CLI is run, and an
// alias or a record of a routing policy is neither replaced nor deleted.
func TestRoute53RelayRefusals(t *testing.T) {
	f, gateway, _, events := newRoute53Gateway(t)
	if status, body := post(t, gateway.URL+"/set", `{"name":"other.lab.example.org","type":"A","rrdatas":["203.0.113.9"]}`); status != 403 || !strings.Contains(body, "pinned: route53 ZLAB: app.lab.example.org") {
		t.Fatalf("set outside the pin = %d %s", status, body)
	}
	if len(f.calls) != 0 {
		t.Fatalf("the aws CLI was run for a refused name: %v", f.calls)
	}
	for _, c := range []struct{ path, body, says string }{
		{"/set", `{"name":"cdn.app.lab.example.org","type":"A","rrdatas":["203.0.113.9"]}`, "is an alias to d111111abcdef8.cloudfront.net, which isotty-dns does not change"},
		{"/delete", `{"name":"cdn.app.lab.example.org","type":"A"}`, "is an alias to"},
		{"/delete", `{"name":"blue.app.lab.example.org","type":"A"}`, "is a record of a routing policy (blue)"},
	} {
		if status, body := post(t, gateway.URL+c.path, c.body); status != http.StatusConflict || !strings.Contains(body, c.says) {
			t.Errorf("%s %s = %d %s", c.path, c.body, status, body)
		}
	}
	for _, call := range f.calls {
		if call[1] == "change-resource-record-sets" {
			t.Fatalf("a record the relay does not change was changed: %v", call)
		}
	}
	if status, body := post(t, gateway.URL+"/delete", `{"name":"gone.app.lab.example.org","type":"A"}`); status != 404 {
		t.Fatalf("delete of no record = %d %s", status, body)
	}
	if got := (*events)[0]; got.Result != "refused" {
		t.Fatalf("the refusal's event = %+v", got)
	}
	if got := (*events)[1]; !strings.Contains(got.Result, "is an alias to") {
		t.Fatalf("the alias's event = %+v", got)
	}
}

// What Route 53 refuses reaches the VM in the aws CLI's words.
func TestRoute53RelayRelaysTheRefusal(t *testing.T) {
	f, gateway, _, _ := newRoute53Gateway(t)
	relay := NewRelay(ProjectConfig{Provider: ProviderRoute53, Zones: []Zone{{HostedZone: "ZGONE", Names: []string{"app.lab.example.org"}}}}, f.client(""), t.TempDir(), "abc")
	other := httptest.NewServer(Handler(relay, func(ChangeEvent) error { return nil }))
	defer other.Close()
	_ = gateway
	if status, body := get(t, other.URL+"/list"); status != http.StatusBadGateway || !strings.Contains(body, "NoSuchHostedZone") {
		t.Fatalf("list of a zone that is gone = %d %s", status, body)
	}
}

func TestRoute53Config(t *testing.T) {
	if _, err := File.Parse([]byte("provider: route53\nzones:\n- hosted_zone: Z0123456789ABC\n  names: [lab.example.org]\n")); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{
		"provider: route53\nzones:\n- hosted_zone: Z1\n  project: example-project\n  names: [lab.example.org]\n",
		"provider: route53\nzones:\n- hosted_zone: /hostedzone/Z1\n  names: [lab.example.org]\n",
		"provider: route53\nzones:\n- project: example-project\n  managed_zone: test-zone\n  names: [lab.example.org]\n",
		"provider: clouddns\nzones:\n- project: example-project\n  managed_zone: test-zone\n  hosted_zone: Z1\n  names: [lab.example.org]\n",
		"provider: clouddns\nzones:\n- hosted_zone: Z1\n  names: [lab.example.org]\n",
	} {
		if _, err := File.Parse([]byte(bad)); err == nil {
			t.Errorf("accepted:\n%s", bad)
		}
	}
	// A zone swapped for another, or the provider for another, is not what
	// was pinned.
	home := t.TempDir()
	if err := pin.Save(home, "abc", PinKind, route53Config()); err != nil {
		t.Fatal(err)
	}
	moved := ProjectConfig{Provider: ProviderRoute53, Zones: []Zone{{HostedZone: "ZOTHER", Names: []string{"app.lab.example.org"}}}}
	if _, err := File.Verify(home, "abc", moved); err == nil || !strings.Contains(err.Error(), "differs from what is pinned") {
		t.Fatalf("another hosted zone under the pin = %v", err)
	}
	if _, err := File.Verify(home, "abc", route53Config()); err != nil {
		t.Fatalf("the pinned config under its pin = %v", err)
	}
	if err := SaveHostConfig(home, "abc", HostConfig{Profile: "work"}); err != nil {
		t.Fatal(err)
	}
	if host, err := LoadHostConfig(home, "abc"); err != nil || host.Profile != "work" {
		t.Fatalf("host config = %+v, %v", host, err)
	}
	if host, err := LoadHostConfig(home, "other"); err != nil || host.Profile != "" {
		t.Fatalf("host config of another project = %+v, %v", host, err)
	}
	if err := SaveHostConfig(home, "abc", HostConfig{Profile: "a b; rm"}); err == nil {
		t.Fatal("a profile that is no name was kept")
	}
}

func TestRoute53RecordNames(t *testing.T) {
	for in, want := range map[string]string{
		"app.lab.example.org.":      "app.lab.example.org",
		`\052.app.lab.example.org.`: "*.app.lab.example.org",
		`_dmarc.Lab.Example.org.`:   "_dmarc.lab.example.org",
	} {
		if got := recordName(in); got != want {
			t.Errorf("recordName(%q) = %q, want %q", in, got, want)
		}
	}
}

// The VM's client reads Route 53's zones and records as it does Cloud
// DNS's, and says what it does not change.
func TestClientScriptOnRoute53(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not installed")
	}
	_, gateway, _, _ := newRoute53Gateway(t)
	script := filepath.Join(t.TempDir(), "isotty-dns")
	if err := os.WriteFile(script, []byte(strings.ReplaceAll(clientScript, "http://127.0.0.1:__ISOTTY_GATEWAY_PORT__/dns", gateway.URL)), 0o755); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) (string, int) {
		cmd := exec.Command("python3", append([]string{script}, args...)...)
		out, err := cmd.CombinedOutput()
		code := 0
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			code = exitErr.ExitCode()
		} else if err != nil {
			t.Fatal(err)
		}
		return string(out), code
	}
	if out, code := run("status"); code != 0 || !strings.Contains(out, "(route53)") || !strings.Contains(out, "ZLAB: app.lab.example.org and the names under them") {
		t.Fatalf("status = %q, %d", out, code)
	}
	out, code := run("list")
	if code != 0 || !strings.Contains(out, "*.app.lab.example.org\tCNAME\t60\tapp.lab.example.org.\n") ||
		!strings.Contains(out, "cdn.app.lab.example.org\tA\t0\t\t(an alias to d111111abcdef8.cloudfront.net; not changed by isotty-dns)") {
		t.Fatalf("list = %q, %d", out, code)
	}
	if out, code := run("set", "TXT", "app.lab.example.org", `"v=1"`, "--ttl", "60"); code != 0 || !strings.Contains(out, "# pending") || !strings.Contains(out, "app.lab.example.org\tTXT\t60\t\"v=1\"") {
		t.Fatalf("set = %q, %d", out, code)
	}
	if out, code := run("set", "A", "cdn.app.lab.example.org", "203.0.113.9"); code != 1 || !strings.Contains(out, "which isotty-dns does not change") {
		t.Fatalf("set at an alias = %q, %d", out, code)
	}
}
