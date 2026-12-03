package xcode

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Request is what the VM asks of one operation. Paths are as the VM names
// them, under its workspace.
type Request struct {
	Project     string   `json:"project,omitempty"`
	Workspace   string   `json:"workspace,omitempty"`
	Scheme      string   `json:"scheme,omitempty"`
	Destination string   `json:"destination,omitempty"`
	Device      string   `json:"device,omitempty"`
	Settings    []string `json:"settings,omitempty"`
	OnlyTesting []string `json:"only_testing,omitempty"`
	SkipTesting []string `json:"skip_testing,omitempty"`
	TestPlan    string   `json:"test_plan,omitempty"`
	// Parallel is "yes" or "no" for -parallel-testing-enabled; empty
	// leaves it to the scheme.
	Parallel string `json:"parallel,omitempty"`
	// Uninstall names apps to take off the test's simulator before the
	// test, so it starts from a first launch.
	Uninstall []string `json:"uninstall,omitempty"`
	// XCConfig is a file under the workspace that xcodebuild layers over
	// the project's build settings.
	XCConfig string `json:"xcconfig,omitempty"`
	Archive  string `json:"archive,omitempty"`
}

var (
	// A value that becomes one argument of xcodebuild: printable, and not
	// a flag.
	argPattern     = regexp.MustCompile(`^[^-\x00-\x1f\x7f][^\x00-\x1f\x7f]*$`)
	settingPattern = regexp.MustCompile(`^([A-Z_][A-Z0-9_]*)=([^\x00-\x1f\x7f]*)$`)
	testPattern    = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_./-]*$`)
	idPattern      = regexp.MustCompile(`^[0-9]{8}-[0-9]{6}-[0-9a-f]{8}$`)
	bundlePattern  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]*$`)
	// The keys of a destination xcodebuild documents.
	destinationKeys = []string{"platform", "name", "OS", "id", "arch", "variant"}
	devicePlatforms = []string{"iOS", "watchOS", "tvOS", "visionOS"}
	// placing are the build settings that say where the build writes.
	// The relay keeps a project's build output under its own directory on
	// the host: written elsewhere, a product could land in the synced
	// project, or install could take another app than the one checked.
	placing = []string{
		"SYMROOT", "OBJROOT", "DSTROOT", "BUILD_DIR", "BUILD_ROOT", "BUILT_PRODUCTS_DIR",
		"CONFIGURATION_BUILD_DIR", "TARGET_BUILD_DIR", "CONFIGURATION_TEMP_DIR", "PROJECT_TEMP_DIR",
		"TARGET_TEMP_DIR", "SHARED_PRECOMPS_DIR", "DERIVED_DATA_DIR", "DEPLOYMENT_LOCATION", "INSTALL_PATH",
	}
)

// Destination is a request's destination, read.
type Destination struct {
	// Kind is simulator, macos or device.
	Kind string
	// Generic is a generic/platform= destination: any device of the
	// platform, none in particular.
	Generic bool
	// Device is the UDID a destination names by id.
	Device string
	// Platform, Name and OS are what the destination says of them.
	Platform, Name, OS string
}

// ParseDestination reads a destination as xcodebuild takes it, and refuses
// one that is not of a kind it knows, so the agreement is checked against
// what xcodebuild will do.
func ParseDestination(raw string) (Destination, error) {
	if !argPattern.MatchString(raw) {
		return Destination{}, fmt.Errorf("invalid destination %q", raw)
	}
	fields := map[string]string{}
	generic := false
	if rest, ok := strings.CutPrefix(raw, "generic/"); ok {
		generic = true
		raw = rest
	}
	for _, part := range strings.Split(raw, ",") {
		key, value, ok := strings.Cut(part, "=")
		if !ok || !slices.Contains(destinationKeys, key) || value == "" {
			return Destination{}, fmt.Errorf("invalid destination part %q: write the destination as xcodebuild takes it, such as platform=iOS Simulator,name=iPhone 16", part)
		}
		if _, seen := fields[key]; seen {
			return Destination{}, fmt.Errorf("destination names %s twice", key)
		}
		fields[key] = value
	}
	if generic && len(fields) != 1 {
		return Destination{}, fmt.Errorf("a generic destination names only its platform, as generic/platform=iOS")
	}
	platform := fields["platform"]
	d := Destination{Generic: generic, Device: fields["id"], Platform: platform, Name: fields["name"], OS: fields["OS"]}
	switch {
	case strings.HasSuffix(platform, " Simulator"):
		d.Kind = "simulator"
	case platform == "macOS":
		d.Kind = "macos"
	case slices.Contains(devicePlatforms, platform):
		d.Kind = "device"
		if !generic && d.Device == "" {
			return Destination{}, fmt.Errorf("a %s device destination names the device by id, its UDID; `isotty-xcode devices` lists them", platform)
		}
	case platform == "" && d.Device != "":
		return Destination{}, fmt.Errorf("name the platform with the id, as platform=iOS,id=%s", d.Device)
	default:
		return Destination{}, fmt.Errorf("unknown platform %q", platform)
	}
	return d, nil
}

// RefusedError is a request outside the agreement or of a wrong shape,
// refused before anything runs on the host.
type RefusedError struct{ msg string }

func (e *RefusedError) Error() string { return e.msg }

func refused(format string, args ...any) error {
	return &RefusedError{fmt.Sprintf(format, args...)}
}

// check reads a request for an operation against the agreement; what it
// cannot know before xcodebuild says which team signs is checked later, by
// checkTeams.
func (c ProjectConfig) check(operation string, req Request) (Destination, error) {
	if !c.allows(operation) {
		return Destination{}, refused("%s is not an operation this project may run on the host; it may: %s", operation, strings.Join(c.Allow, ", "))
	}
	if operation == "validate" || operation == "upload" {
		if !idPattern.MatchString(req.Archive) {
			return Destination{}, refused("invalid archive id %q; `isotty-xcode archive` prints it", req.Archive)
		}
		return Destination{}, nil
	}
	if (req.Project == "") == (req.Workspace == "") {
		return Destination{}, refused("name the project with --project or the workspace with --workspace, one of them")
	}
	if !argPattern.MatchString(req.Scheme) {
		return Destination{}, refused("invalid scheme %q", req.Scheme)
	}
	for _, setting := range req.Settings {
		m := settingPattern.FindStringSubmatch(setting)
		if m == nil {
			return Destination{}, refused("invalid build setting %q: write it as KEY=VALUE", setting)
		}
		if slices.Contains(placing, m[1]) {
			return Destination{}, refused("%s says where the build writes, and the relay keeps the build output in its own place on the host; leave it out", m[1])
		}
	}
	for _, test := range append(slices.Clone(req.OnlyTesting), req.SkipTesting...) {
		if operation != "test" || !testPattern.MatchString(test) {
			return Destination{}, refused("invalid test identifier %q: write it as Target, Target/Class or Target/Class/method", test)
		}
	}
	if req.TestPlan != "" && (operation != "test" || !argPattern.MatchString(req.TestPlan)) {
		return Destination{}, refused("invalid test plan %q", req.TestPlan)
	}
	if req.Parallel != "" && (operation != "test" || (req.Parallel != "yes" && req.Parallel != "no")) {
		return Destination{}, refused("parallel testing is yes or no, for a test")
	}
	for _, app := range req.Uninstall {
		if operation != "test" || !bundlePattern.MatchString(app) {
			return Destination{}, refused("invalid bundle id %q to uninstall: a test takes it off its simulator", app)
		}
	}
	if operation == "install" {
		if !slices.Contains(c.Devices, req.Device) {
			return Destination{}, refused("device %q is not one this project may install on: %s", req.Device, list(c.Devices))
		}
		return Destination{Kind: "device", Device: req.Device}, nil
	}
	destination, err := ParseDestination(req.Destination)
	if err != nil {
		return Destination{}, &RefusedError{err.Error()}
	}
	if len(req.Uninstall) > 0 && destination.Kind != "simulator" {
		return Destination{}, refused("apps are uninstalled before a test on a simulator only; a device or the Mac is the human's own")
	}
	if operation == "archive" {
		if !destination.Generic || destination.Kind == "simulator" {
			return Destination{}, refused("an archive is built for generic/platform=iOS, generic/platform=macOS or another generic device platform")
		}
		if !slices.Contains(c.Destinations, destination.Kind) {
			return Destination{}, refused("%s destinations are not ones this project may use: %s", destination.Kind, strings.Join(c.Destinations, ", "))
		}
		return destination, nil
	}
	if !slices.Contains(c.Destinations, destination.Kind) {
		return Destination{}, refused("%s destinations are not ones this project may use: %s", destination.Kind, strings.Join(c.Destinations, ", "))
	}
	if destination.Device != "" && destination.Kind == "device" && !slices.Contains(c.Devices, destination.Device) {
		return Destination{}, refused("device %s is not one this project may use: %s", destination.Device, list(c.Devices))
	}
	return destination, nil
}

// signs reports whether a build for the destination signs for a team:
// one for a device or the Mac does, one for a simulator does not.
func (d Destination) signs() bool {
	return d.Kind == "device" || d.Kind == "macos"
}

// checkTeams refuses a build whose targets would be signed for a team the
// agreement does not name, as xcodebuild resolved DEVELOPMENT_TEAM with the
// request's build settings.
func (c ProjectConfig) checkTeams(teams []string) error {
	for _, team := range teams {
		if team != "" && !slices.Contains(c.Teams, team) {
			return refused("the build would sign for team %s, which is not one this project may sign for: %s", team, list(c.Teams))
		}
	}
	return nil
}
