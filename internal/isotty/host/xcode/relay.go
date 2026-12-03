package xcode

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/yazawa/isotty/internal/isotty/host/hosttmp"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Tools runs xcodebuild, xcrun and plutil; the host's, or a fake in tests.
type Tools interface {
	// Run runs the tool with its output going to out.
	Run(ctx context.Context, out io.Writer, name string, args ...string) error
	// Output runs the tool and returns what it wrote to stdout.
	Output(ctx context.Context, name string, args ...string) ([]byte, error)
}

type hostTools struct{}

// Run keeps the Mac from sleeping for want of use while the command runs,
// with caffeinate -i bound to it: a build or test takes minutes and a
// sleep cuts it, while the human's own settings are back as soon as it
// ends. A closed lid still sleeps.
func (hostTools) Run(ctx context.Context, out io.Writer, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdout, cmd.Stderr = out, out
	ownGroup(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	awake := exec.Command("caffeinate", "-i", "-w", strconv.Itoa(cmd.Process.Pid))
	if err := awake.Start(); err != nil {
		return errors.Join(fmt.Errorf("keep the host awake: %w", err), cmd.Process.Kill(), cmd.Wait())
	}
	err := cmd.Wait()
	// caffeinate ends with the process it waits for.
	return errors.Join(err, awake.Wait())
}

func (hostTools) Output(ctx context.Context, name string, args ...string) ([]byte, error) {
	var stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

// Host is the host's own xcodebuild and xcrun.
var Host Tools = hostTools{}

// Available tells whether the host has Xcode's command line: the relay is
// served only where it does.
func Available() error {
	for _, name := range []string{"xcodebuild", "xcrun", "plutil", "caffeinate"} {
		if _, err := exec.LookPath(name); err != nil {
			return fmt.Errorf("%s is not on this host; the Xcode relay needs a Mac with Xcode: %w", name, err)
		}
	}
	return nil
}

// Dir is where the host keeps a project's build output: apart from the
// project so the sync does not carry it, and in the temporary directory,
// since all of it can be built again; see package hosttmp.
func Dir(projectHash string) string {
	return hosttmp.Dir("xcode", projectHash)
}

// Relay runs the operations of one project within its agreement.
type Relay struct {
	cfg   ProjectConfig
	tools Tools
	// workspace is the workspace as the VM names it, project the host's
	// copy of it.
	workspace, project string
	// flush waits for the sync to carry the VM's writes to the host.
	flush func() error
	dir   string
}

// locks runs one operation at a time per project, since they share
// DerivedData. They are kept per build directory rather than per Relay: the
// daemon makes a new Relay each time it reads the project's config again,
// and an operation still running on the old one holds the same lock.
var locks sync.Map

func (r *Relay) lock() func() {
	mu, _ := locks.LoadOrStore(r.dir, &sync.Mutex{})
	mu.(*sync.Mutex).Lock()
	return mu.(*sync.Mutex).Unlock
}

func NewRelay(cfg ProjectConfig, tools Tools, workspace, project string, flush func() error, dir string) *Relay {
	return &Relay{cfg: cfg, tools: tools, workspace: workspace, project: project, flush: flush, dir: dir}
}

// Event is an operation that changed something outside the host's build
// output, or that was refused, for the VM audit log.
type Event struct {
	Operation   string
	Project     string
	Scheme      string
	Destination string
	Settings    []string
	Archive     string
	Bundles     []Bundle
	Result      string
}

// Bundle is what an archive holds: the app and what it embeds.
type Bundle struct {
	Path    string `json:"path"`
	ID      string `json:"id"`
	Version string `json:"version"`
	Build   string `json:"build"`
}

// Result is the last line of an operation's answer.
type Result struct {
	OK          bool            `json:"ok"`
	Error       string          `json:"error,omitempty"`
	Summary     json.RawMessage `json:"summary,omitempty"`
	Attachments []string        `json:"attachments,omitempty"`
	Run         string          `json:"run,omitempty"`
	Archive     string          `json:"archive,omitempty"`
	Bundles     []Bundle        `json:"bundles,omitempty"`
}

func newID() string {
	raw := make([]byte, 4)
	if _, err := rand.Read(raw); err != nil {
		panic(err)
	}
	return time.Now().UTC().Format("20060102-150405") + "-" + hex.EncodeToString(raw)
}

// locate turns a path in the VM's workspace into the host's copy, under
// the project as the host finds it: a symlink that leads out of the project
// is refused.
func (r *Relay) locate(vmPath string) (string, error) {
	cleaned := path.Clean(vmPath)
	if !path.IsAbs(cleaned) || !strings.HasPrefix(cleaned, r.workspace+"/") {
		return "", refused("%s is not under %s; only the project is built on the host", vmPath, r.workspace)
	}
	project, err := filepath.EvalSymlinks(r.project)
	if err != nil {
		return "", err
	}
	hostPath, err := filepath.EvalSymlinks(filepath.Join(project, filepath.FromSlash(strings.TrimPrefix(cleaned, r.workspace+"/"))))
	if err != nil {
		if os.IsNotExist(err) {
			return "", refused("%s is not on the host; is it synced? `isotty-sync status` tells", vmPath)
		}
		return "", err
	}
	if !strings.HasPrefix(hostPath, project+string(filepath.Separator)) {
		return "", refused("%s leads outside the project on the host", vmPath)
	}
	return hostPath, nil
}

// common is what every xcodebuild of a request takes: the project or
// workspace, the scheme, the destination, DerivedData and build settings.
func (r *Relay) common(req Request, destination string) ([]string, error) {
	var args []string
	if req.Project != "" {
		p, err := r.locate(req.Project)
		if err != nil {
			return nil, err
		}
		args = append(args, "-project", p)
	} else {
		w, err := r.locate(req.Workspace)
		if err != nil {
			return nil, err
		}
		args = append(args, "-workspace", w)
	}
	args = append(args, "-scheme", req.Scheme, "-destination", destination, "-derivedDataPath", filepath.Join(r.dir, "DerivedData"))
	if req.XCConfig != "" {
		x, err := r.locate(req.XCConfig)
		if err != nil {
			return nil, err
		}
		args = append(args, "-xcconfig", x)
	}
	return append(args, req.Settings...), nil
}

// targetSettings is what -showBuildSettings -json says of each target.
type targetSettings struct {
	Target   string            `json:"target"`
	Settings map[string]string `json:"buildSettings"`
}

func (r *Relay) buildSettings(ctx context.Context, action string, common []string) ([]targetSettings, error) {
	out, err := r.tools.Output(ctx, "xcodebuild", append(append([]string{action}, common...), "-showBuildSettings", "-json")...)
	if err != nil {
		return nil, err
	}
	var targets []targetSettings
	if err := json.Unmarshal(out, &targets); err != nil {
		return nil, fmt.Errorf("read the build settings xcodebuild printed: %w", err)
	}
	return targets, nil
}

// signing checks the teams a signed build would sign for, and answers the
// flag that lets Xcode's automatic signing fetch what it needs, as it does
// when the human builds in Xcode.
func (r *Relay) signing(ctx context.Context, action string, common []string) ([]string, []targetSettings, error) {
	targets, err := r.buildSettings(ctx, action, common)
	if err != nil {
		return nil, nil, err
	}
	var teams []string
	for _, t := range targets {
		teams = append(teams, t.Settings["DEVELOPMENT_TEAM"])
	}
	if err := r.cfg.checkTeams(teams); err != nil {
		return nil, nil, err
	}
	return []string{"-allowProvisioningUpdates"}, targets, nil
}

// Build runs xcodebuild build.
func (r *Relay) Build(ctx context.Context, out io.Writer, req Request) (Result, error) {
	destination, err := r.cfg.check("build", req)
	if err != nil {
		return Result{}, err
	}
	return Result{OK: true}, r.build(ctx, out, "build", req, destination, nil)
}

// build runs xcodebuild for the action, with extra arguments that only
// the action takes.
func (r *Relay) build(ctx context.Context, out io.Writer, action string, req Request, destination Destination, extra []string) error {
	common, err := r.prepare(req, req.Destination)
	if err != nil {
		return err
	}
	args := append([]string{action}, common...)
	if destination.signs() {
		flags, _, err := r.signing(ctx, action, common)
		if err != nil {
			return err
		}
		args = append(args, flags...)
	}
	return r.tools.Run(ctx, out, "xcodebuild", append(args, extra...)...)
}

func (r *Relay) prepare(req Request, destination string) ([]string, error) {
	if err := r.flush(); err != nil {
		return nil, fmt.Errorf("waiting for the sync to carry the workspace to the host failed: %w", err)
	}
	if err := hosttmp.Prepare(r.dir); err != nil {
		return nil, err
	}
	return r.common(req, destination)
}

// Test runs xcodebuild test into a result bundle on the host, and answers
// what xcresulttool reads of it, with the attachments exported for the VM
// to fetch.
func (r *Relay) Test(ctx context.Context, out io.Writer, req Request) (Result, error) {
	destination, err := r.cfg.check("test", req)
	if err != nil {
		return Result{}, err
	}
	id := newID()
	bundle := filepath.Join(r.dir, "results", id+".xcresult")
	if err := os.MkdirAll(filepath.Dir(bundle), 0o700); err != nil {
		return Result{}, err
	}
	extra := []string{"-resultBundlePath", bundle}
	for _, test := range req.OnlyTesting {
		extra = append(extra, "-only-testing:"+test)
	}
	for _, test := range req.SkipTesting {
		extra = append(extra, "-skip-testing:"+test)
	}
	if req.TestPlan != "" {
		extra = append(extra, "-testPlan", req.TestPlan)
	}
	if req.Parallel != "" {
		extra = append(extra, "-parallel-testing-enabled", map[string]string{"yes": "YES", "no": "NO"}[req.Parallel])
	}
	if len(req.Uninstall) > 0 {
		if err := r.uninstall(ctx, out, destination, req.Uninstall); err != nil {
			return Result{}, err
		}
	}
	testErr := r.build(ctx, out, "test", req, destination, extra)
	if _, err := os.Stat(bundle); err != nil {
		// No bundle: xcodebuild stopped before testing, and its log says why.
		return Result{}, testErr
	}
	result := Result{OK: testErr == nil, Run: id}
	summary, err := r.tools.Output(ctx, "xcrun", "xcresulttool", "get", "test-results", "summary", "--path", bundle, "--compact")
	if err != nil {
		return Result{}, errors.Join(testErr, err)
	}
	result.Summary = summary
	exported := filepath.Join(r.dir, "attachments", id)
	if err := os.MkdirAll(exported, 0o700); err != nil {
		return Result{}, err
	}
	if err := r.tools.Run(ctx, out, "xcrun", "xcresulttool", "export", "attachments", "--path", bundle, "--output-path", exported); err != nil {
		return Result{}, errors.Join(testErr, err)
	}
	entries, err := os.ReadDir(exported)
	if err != nil {
		return Result{}, err
	}
	for _, e := range entries {
		if e.Type().IsRegular() {
			result.Attachments = append(result.Attachments, e.Name())
		}
	}
	if testErr != nil {
		result.Error = testErr.Error()
	}
	return result, nil
}

// Attachment is the file a test run exported, for the VM to fetch.
func (r *Relay) Attachment(run, name string) (string, error) {
	if !idPattern.MatchString(run) || name == "" || name != filepath.Base(name) || strings.HasPrefix(name, ".") {
		return "", refused("no such attachment")
	}
	p := filepath.Join(r.dir, "attachments", run, name)
	info, err := os.Lstat(p)
	if err != nil || !info.Mode().IsRegular() {
		return "", refused("no such attachment")
	}
	return p, nil
}

// Device is a device paired with the host, as devicectl lists it.
type Device struct {
	UDID      string `json:"udid"`
	Name      string `json:"name"`
	Model     string `json:"model"`
	Platform  string `json:"platform"`
	Connected bool   `json:"connected"`
	Agreed    bool   `json:"agreed"`
}

// Devices lists the devices paired with the host.
func (r *Relay) Devices(ctx context.Context) ([]Device, error) {
	return ListDevices(ctx, r.tools, r.cfg.Devices, r.dir)
}

// ListDevices asks devicectl for the devices paired with the host, marking
// those agreed to.
func ListDevices(ctx context.Context, tools Tools, agreed []string, scratch string) ([]Device, error) {
	if err := hosttmp.Prepare(scratch); err != nil {
		return nil, err
	}
	file, err := os.CreateTemp(scratch, "devices-*.json")
	if err != nil {
		return nil, err
	}
	file.Close()
	defer os.Remove(file.Name())
	if _, err := tools.Output(ctx, "xcrun", "devicectl", "list", "devices", "--json-output", file.Name()); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(file.Name())
	if err != nil {
		return nil, err
	}
	var listed struct {
		Result struct {
			Devices []struct {
				Hardware struct {
					UDID     string `json:"udid"`
					Platform string `json:"platform"`
					Model    string `json:"marketingName"`
					Reality  string `json:"reality"`
				} `json:"hardwareProperties"`
				Properties struct {
					Name string `json:"name"`
				} `json:"deviceProperties"`
				Connection struct {
					Tunnel string `json:"tunnelState"`
				} `json:"connectionProperties"`
			} `json:"devices"`
		} `json:"result"`
	}
	if err := json.Unmarshal(data, &listed); err != nil {
		return nil, fmt.Errorf("read what devicectl listed: %w", err)
	}
	devices := []Device{}
	for _, d := range listed.Result.Devices {
		// devicectl lists the simulators too, as "simulated".
		if d.Hardware.UDID == "" || d.Hardware.Reality != "physical" {
			continue
		}
		devices = append(devices, Device{
			UDID: d.Hardware.UDID, Name: d.Properties.Name, Model: d.Hardware.Model, Platform: d.Hardware.Platform,
			Connected: d.Connection.Tunnel != "unavailable", Agreed: slices.Contains(agreed, d.Hardware.UDID),
		})
	}
	return devices, nil
}

// Install builds for an agreed device and installs the scheme's app on it.
func (r *Relay) Install(ctx context.Context, out io.Writer, req Request) (Result, error) {
	if _, err := r.cfg.check("install", req); err != nil {
		return Result{}, err
	}
	devices, err := r.Devices(ctx)
	if err != nil {
		return Result{}, err
	}
	i := slices.IndexFunc(devices, func(d Device) bool { return d.UDID == req.Device })
	if i < 0 {
		return Result{}, fmt.Errorf("device %s is not paired with the host; ask the human to connect it", req.Device)
	}
	raw := "platform=" + devices[i].Platform + ",id=" + req.Device
	common, err := r.prepare(req, raw)
	if err != nil {
		return Result{}, err
	}
	flags, targets, err := r.signing(ctx, "build", common)
	if err != nil {
		return Result{}, err
	}
	if err := r.tools.Run(ctx, out, "xcodebuild", append(append([]string{"build"}, common...), flags...)...); err != nil {
		return Result{}, err
	}
	app := ""
	for _, t := range targets {
		if t.Settings["PRODUCT_TYPE"] == "com.apple.product-type.application" {
			app = filepath.Join(t.Settings["TARGET_BUILD_DIR"], t.Settings["FULL_PRODUCT_NAME"])
			break
		}
	}
	if app == "" {
		return Result{}, refused("scheme %s builds no app to install", req.Scheme)
	}
	if err := r.tools.Run(ctx, out, "xcrun", "devicectl", "device", "install", "app", "--device", req.Device, app); err != nil {
		return Result{}, err
	}
	return Result{OK: true}, nil
}

func (r *Relay) archivePath(id string) string {
	return filepath.Join(r.dir, "archives", id+".xcarchive")
}

// Archive runs xcodebuild archive into the host's build output and
// answers its id and what it holds.
func (r *Relay) Archive(ctx context.Context, out io.Writer, req Request) (Result, error) {
	if _, err := r.cfg.check("archive", req); err != nil {
		return Result{}, err
	}
	common, err := r.prepare(req, req.Destination)
	if err != nil {
		return Result{}, err
	}
	flags, _, err := r.signing(ctx, "archive", common)
	if err != nil {
		return Result{}, err
	}
	id := newID()
	archive := r.archivePath(id)
	if err := os.MkdirAll(filepath.Dir(archive), 0o700); err != nil {
		return Result{}, err
	}
	if err := r.tools.Run(ctx, out, "xcodebuild", append(append(append([]string{"archive"}, common...), flags...), "-archivePath", archive)...); err != nil {
		return Result{}, err
	}
	bundles, err := r.bundles(ctx, archive)
	if err != nil {
		return Result{}, err
	}
	return Result{OK: true, Archive: id, Bundles: bundles}, nil
}

// Export runs xcodebuild -exportArchive for App Store Connect: to a
// directory on the host for validate, to App Store Connect for upload.
// The versions are left as archived, so what was archived and recorded is
// what is exported.
func (r *Relay) Export(ctx context.Context, out io.Writer, operation string, req Request) (Result, error) {
	if _, err := r.cfg.check(operation, req); err != nil {
		return Result{}, err
	}
	archive := r.archivePath(req.Archive)
	if _, err := os.Stat(archive); err != nil {
		return Result{}, refused("no archive %s on the host; `isotty-xcode archive` makes one", req.Archive)
	}
	bundles, err := r.bundles(ctx, archive)
	if err != nil {
		return Result{}, err
	}
	// The agreement may have changed since the archive was made.
	team, err := r.archiveTeam(ctx, archive)
	if err != nil {
		return Result{}, err
	}
	if err := r.cfg.checkTeams([]string{team}); err != nil {
		return Result{Archive: req.Archive, Bundles: bundles}, err
	}
	destination := "export"
	if operation == "upload" {
		destination = "upload"
	}
	exportDir := filepath.Join(r.dir, "exports", req.Archive+"-"+newID())
	if err := os.MkdirAll(exportDir, 0o700); err != nil {
		return Result{}, err
	}
	options := filepath.Join(exportDir, "ExportOptions.plist")
	plist := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>method</key><string>app-store-connect</string>
<key>destination</key><string>` + destination + `</string>
<key>signingStyle</key><string>automatic</string>
<key>manageAppVersionAndBuildNumber</key><false/>
</dict></plist>
`
	if err := os.WriteFile(options, []byte(plist), 0o600); err != nil {
		return Result{}, err
	}
	if err := r.tools.Run(ctx, out, "xcodebuild", "-exportArchive", "-archivePath", archive, "-exportPath", filepath.Join(exportDir, "out"), "-exportOptionsPlist", options, "-allowProvisioningUpdates"); err != nil {
		return Result{Archive: req.Archive, Bundles: bundles}, err
	}
	return Result{OK: true, Archive: req.Archive, Bundles: bundles}, nil
}

// Status is what the VM is told of the relay.
type Status struct {
	Agreement  ProjectConfig   `json:"agreement"`
	Xcode      string          `json:"xcode"`
	Simulators json.RawMessage `json:"simulators"`
}

func (r *Relay) Status(ctx context.Context) (Status, error) {
	version, err := r.tools.Output(ctx, "xcodebuild", "-version")
	if err != nil {
		return Status{}, err
	}
	simulators, err := r.tools.Output(ctx, "xcrun", "simctl", "list", "devices", "available", "--json")
	if err != nil {
		return Status{}, err
	}
	return Status{Agreement: r.cfg, Xcode: strings.TrimSpace(string(version)), Simulators: simulators}, nil
}

// bundles reads what an archive holds: each app and app extension under
// its Products, with the identifier and versions of its Info.plist.
func (r *Relay) bundles(ctx context.Context, archive string) ([]Bundle, error) {
	products := filepath.Join(archive, "Products")
	var bundles []Bundle
	err := filepath.WalkDir(products, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() || (filepath.Ext(p) != ".app" && filepath.Ext(p) != ".appex") {
			return nil
		}
		info := filepath.Join(p, "Info.plist")
		if _, err := os.Stat(info); err != nil {
			info = filepath.Join(p, "Contents", "Info.plist")
		}
		plist, err := readPlist(ctx, r.tools, info)
		if err != nil {
			return err
		}
		bundle := Bundle{}
		for field, key := range map[*string]string{&bundle.ID: "CFBundleIdentifier", &bundle.Version: "CFBundleShortVersionString", &bundle.Build: "CFBundleVersion"} {
			if *field, err = plistString(plist, key); err != nil {
				return fmt.Errorf("read %s: %w", info, err)
			}
		}
		rel, _ := filepath.Rel(products, p)
		bundle.Path = filepath.ToSlash(rel)
		bundles = append(bundles, bundle)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read what the archive holds: %w", err)
	}
	return bundles, nil
}

// archiveTeam is the team the archive was signed for, as its Info.plist
// says.
func (r *Relay) archiveTeam(ctx context.Context, archive string) (string, error) {
	plist, err := readPlist(ctx, r.tools, filepath.Join(archive, "Info.plist"))
	if err != nil {
		return "", err
	}
	return plistString(plist, "ApplicationProperties", "Team")
}

var runtimePattern = regexp.MustCompile(`SimRuntime\.([A-Za-z]+)-([0-9]+)-([0-9]+)$`)

// simulator finds the simulator a destination names, as xcodebuild would
// pick it: by id, or by name on the runtime its OS names, the newest when
// it names none or "latest".
func (r *Relay) simulator(ctx context.Context, d Destination) (string, error) {
	if d.Device != "" {
		return d.Device, nil
	}
	out, err := r.tools.Output(ctx, "xcrun", "simctl", "list", "devices", "available", "--json")
	if err != nil {
		return "", err
	}
	var listed struct {
		Devices map[string][]struct {
			UDID string `json:"udid"`
			Name string `json:"name"`
		} `json:"devices"`
	}
	if err := json.Unmarshal(out, &listed); err != nil {
		return "", fmt.Errorf("read what simctl listed: %w", err)
	}
	platform := strings.TrimSuffix(d.Platform, " Simulator")
	type candidate struct {
		udid         string
		major, minor int
	}
	var found []candidate
	for runtime, devices := range listed.Devices {
		m := runtimePattern.FindStringSubmatch(runtime)
		if m == nil || m[1] != platform {
			continue
		}
		major, _ := strconv.Atoi(m[2])
		minor, _ := strconv.Atoi(m[3])
		if d.OS != "" && d.OS != "latest" && d.OS != m[2]+"."+m[3] && d.OS != m[2] {
			continue
		}
		for _, device := range devices {
			if device.Name == d.Name {
				found = append(found, candidate{device.UDID, major, minor})
			}
		}
	}
	if len(found) == 0 {
		return "", refused("no %s simulator named %q%s; `isotty-xcode status` lists them", platform, d.Name, map[bool]string{true: " on " + d.OS}[d.OS != ""])
	}
	slices.SortFunc(found, func(a, b candidate) int {
		if a.major != b.major {
			return b.major - a.major
		}
		return b.minor - a.minor
	})
	if len(found) > 1 && found[0].major == found[1].major && found[0].minor == found[1].minor {
		return "", refused("more than one %s simulator is named %q on the same OS; name it by id", platform, d.Name)
	}
	return found[0].udid, nil
}

// uninstall boots the test's simulator and takes the apps off it, so the
// test starts from a first launch. Only the apps named go; the simulator is
// the host's, shared with whatever else the human runs on it.
func (r *Relay) uninstall(ctx context.Context, out io.Writer, d Destination, apps []string) error {
	udid, err := r.simulator(ctx, d)
	if err != nil {
		return err
	}
	if err := r.tools.Run(ctx, out, "xcrun", "simctl", "bootstatus", udid, "-b"); err != nil {
		return err
	}
	// simctl lists the apps as a property list in its old text form,
	// one `"<bundle id>" =` per app; uninstalling one that is not there
	// fails.
	installed, err := r.tools.Output(ctx, "xcrun", "simctl", "listapps", udid)
	if err != nil {
		return err
	}
	for _, app := range apps {
		if !strings.Contains(string(installed), `"`+app+`" =`) {
			fmt.Fprintf(out, "%s is not on simulator %s\n", app, udid)
			continue
		}
		if err := r.tools.Run(ctx, out, "xcrun", "simctl", "uninstall", udid, app); err != nil {
			return err
		}
		fmt.Fprintf(out, "Uninstalled %s from simulator %s\n", app, udid)
	}
	return nil
}
