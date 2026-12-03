package xcode

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	team   = "ABCDE12345"
	device = "00008110-001234560E12801E"
)

func agreement() ProjectConfig {
	return ProjectConfig{
		Allow:        []string{"test", "install", "upload"},
		Destinations: []string{"simulator", "macos", "device"},
		Devices:      []string{device},
		Teams:        []string{team},
	}
}

func TestAgreementNeedsWhatItsOperationsUse(t *testing.T) {
	if err := agreement().Validate(); err != nil {
		t.Fatal(err)
	}
	for name, cfg := range map[string]ProjectConfig{
		"no operation":           {Destinations: []string{"simulator"}},
		"unknown operation":      {Allow: []string{"run"}, Destinations: []string{"simulator"}},
		"no destination":         {Allow: []string{"build"}},
		"install without device": {Allow: []string{"install"}, Destinations: []string{"device"}, Teams: []string{team}},
		"device without team":    {Allow: []string{"build"}, Destinations: []string{"device"}, Devices: []string{device}},
		"upload without team":    {Allow: []string{"upload"}, Destinations: []string{"simulator"}},
		"bad udid":               {Allow: []string{"build"}, Destinations: []string{"device"}, Devices: []string{"iPhone"}, Teams: []string{team}},
	} {
		if err := cfg.Validate(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestDestinationsAreReadAsXcodebuildReadsThem(t *testing.T) {
	for raw, want := range map[string]Destination{
		"platform=iOS Simulator,name=iPhone 16,OS=latest": {Kind: "simulator", Platform: "iOS Simulator", Name: "iPhone 16", OS: "latest"},
		"platform=macOS":                         {Kind: "macos", Platform: "macOS"},
		"platform=macOS,arch=arm64":              {Kind: "macos", Platform: "macOS"},
		"platform=iOS,id=" + device:              {Kind: "device", Device: device, Platform: "iOS"},
		"generic/platform=iOS":                   {Kind: "device", Generic: true, Platform: "iOS"},
		"generic/platform=iOS Simulator":         {Kind: "simulator", Generic: true, Platform: "iOS Simulator"},
		"platform=visionOS Simulator,name=Apple": {Kind: "simulator", Platform: "visionOS Simulator", Name: "Apple"},
	} {
		got, err := ParseDestination(raw)
		if err != nil || got != want {
			t.Errorf("%s: %+v, %v; want %+v", raw, got, err, want)
		}
	}
	for _, raw := range []string{"", "-quiet", "platform=iOS", "id=" + device, "platform=Linux", "platform=iOS Simulator,shell=x", "generic/platform=iOS,name=x", "platform=macOS,platform=iOS"} {
		if _, err := ParseDestination(raw); err == nil {
			t.Errorf("%q accepted", raw)
		}
	}
}

func TestRequestsOutsideTheAgreementAreRefused(t *testing.T) {
	cfg := agreement()
	cfg.Destinations = []string{"simulator", "device"}
	base := Request{Project: "/workspace/App.xcodeproj", Scheme: "App", Destination: "platform=iOS Simulator,name=iPhone 16"}
	with := func(f func(*Request)) Request { r := base; f(&r); return r }
	ok := map[string]Request{
		"build": base,
		"test":  with(func(r *Request) { r.OnlyTesting = []string{"AppTests/LoginTests/testLogin"} }),
	}
	for op, req := range ok {
		if _, err := cfg.check(op, req); err != nil {
			t.Errorf("%s: %v", op, err)
		}
	}
	refusedCases := map[string]struct {
		op  string
		req Request
	}{
		"operation not agreed": {"run", base},
		"kind not agreed":      {"build", with(func(r *Request) { r.Destination = "platform=macOS" })},
		"device not agreed":    {"build", with(func(r *Request) { r.Destination = "platform=iOS,id=00008110-0000000000000000" })},
		"install elsewhere":    {"install", with(func(r *Request) { r.Device = "00008110-0000000000000000" })},
		"flag as scheme":       {"build", with(func(r *Request) { r.Scheme = "-exportArchive" })},
		"bad setting":          {"build", with(func(r *Request) { r.Settings = []string{"-derivedDataPath=/"} })},
		"output elsewhere":     {"build", with(func(r *Request) { r.Settings = []string{"CONFIGURATION_BUILD_DIR=/workspace/out"} })},
		"archive kind":         {"archive", with(func(r *Request) { r.Destination = "generic/platform=macOS" })},
		"tests on build":       {"build", with(func(r *Request) { r.OnlyTesting = []string{"AppTests"} })},
		"both project kinds":   {"build", with(func(r *Request) { r.Workspace = "/workspace/App.xcworkspace" })},
		"archive to simulator": {"archive", with(func(r *Request) { r.Destination = "generic/platform=iOS Simulator" })},
		"archive to a device":  {"archive", with(func(r *Request) { r.Destination = "platform=iOS,id=" + device })},
		"bad archive id":       {"upload", with(func(r *Request) { r.Archive = "../x" })},
	}
	for name, c := range refusedCases {
		_, err := cfg.check(c.op, c.req)
		if _, isRefusal := err.(*RefusedError); !isRefusal {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := cfg.checkTeams([]string{"", team}); err != nil {
		t.Error(err)
	}
	if err := cfg.checkTeams([]string{"ZZZZZ99999"}); err == nil {
		t.Error("another team accepted")
	}
}

// fakeTools records what the relay runs and answers as Xcode would.
type fakeTools struct {
	t        *testing.T
	calls    []string
	team     string
	appDir   string
	failTest bool
}

func (f *fakeTools) Run(_ context.Context, out io.Writer, name string, args ...string) error {
	f.calls = append(f.calls, name+" "+strings.Join(args, " "))
	fmt.Fprintf(out, "running %s\nwarning: a warning\n", args[0])
	switch {
	case name == "xcodebuild" && args[0] == "test":
		bundle := args[flagAt(args, "-resultBundlePath")+1]
		if err := os.MkdirAll(bundle, 0o755); err != nil {
			return err
		}
		if f.failTest {
			fmt.Fprintln(out, "** TEST FAILED **")
			return fmt.Errorf("exit status 65")
		}
	case name == "xcodebuild" && args[0] == "archive":
		app := filepath.Join(args[flagAt(args, "-archivePath")+1], "Products", "Applications", "App.app")
		if err := os.MkdirAll(app, 0o755); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(app, "Info.plist"), nil, 0o644)
	case name == "xcrun" && args[1] == "export":
		dir := args[flagAt(args, "--output-path")+1]
		return os.WriteFile(filepath.Join(dir, "shot.png"), []byte("png"), 0o644)
	}
	return nil
}

func flagAt(args []string, flag string) int {
	for i, a := range args {
		if a == flag {
			return i
		}
	}
	panic("no " + flag)
}

func (f *fakeTools) Output(_ context.Context, name string, args ...string) ([]byte, error) {
	f.calls = append(f.calls, name+" "+strings.Join(args, " "))
	switch {
	case name == "xcodebuild" && args[len(args)-1] == "-json":
		return json.Marshal([]targetSettings{{Target: "App", Settings: map[string]string{
			"DEVELOPMENT_TEAM": f.team, "PRODUCT_TYPE": "com.apple.product-type.application",
			"TARGET_BUILD_DIR": f.appDir, "FULL_PRODUCT_NAME": "App.app",
		}}})
	case name == "xcrun" && args[0] == "simctl" && args[1] == "list":
		return []byte(`{"devices":{"com.apple.CoreSimulator.SimRuntime.iOS-26-4":[{"udid":"OLD","name":"iPhone 16"}],"com.apple.CoreSimulator.SimRuntime.iOS-27-2":[{"udid":"NEW","name":"iPhone 16"}],"com.apple.CoreSimulator.SimRuntime.watchOS-11-2":[{"udid":"WATCH","name":"iPhone 16"}]}}`), nil
	case name == "xcrun" && args[0] == "simctl" && args[1] == "listapps":
		return []byte(`{
    "org.example.app" =     {
        CFBundleIdentifier = "org.example.app";
    };
}`), nil
	case name == "xcrun" && args[0] == "xcresulttool":
		return []byte(`{"result":"Passed","totalTestCount":1}`), nil
	case name == "xcrun" && args[0] == "devicectl":
		return nil, os.WriteFile(args[len(args)-1], []byte(`{"result":{"devices":[{"hardwareProperties":{"udid":"`+device+`","platform":"iOS","marketingName":"iPhone 15","reality":"physical"},"deviceProperties":{"name":"phone"},"connectionProperties":{"tunnelState":"connected"}},{"hardwareProperties":{"udid":"1B987684-6136-4EE6-9EEF-ED044758E8EC","platform":"iOS","reality":"simulated"},"deviceProperties":{"name":"sim"}}]}}`), 0o644)
	case name == "plutil" && strings.HasSuffix(args[len(args)-1], ".xcarchive/Info.plist"):
		return []byte(`<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict><key>ApplicationProperties</key><dict><key>ApplicationPath</key><string>Applications/App.app</string><key>Team</key><string>` + f.team + `</string><key>Architectures</key><array><string>arm64</string></array></dict><key>CreationDate</key><date>2026-12-02T22:23:19Z</date><key>Version</key><integer>2</integer></dict></plist>`), nil
	case name == "plutil":
		return []byte(`<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict><key>CFBundleIdentifier</key><string>org.example.app</string><key>CFBundleShortVersionString</key><string>1.2</string><key>CFBundleVersion</key><string>7</string><key>UIRequiresFullScreen</key><true/></dict></plist>`), nil
	}
	f.t.Fatalf("unexpected %s %v", name, args)
	return nil, nil
}

type harness struct {
	tools   *fakeTools
	server  *httptest.Server
	events  []Event
	project string
	dir     string
}

func newHarness(t *testing.T) *harness {
	project := t.TempDir()
	if err := os.MkdirAll(filepath.Join(project, "ios", "App.xcodeproj"), 0o755); err != nil {
		t.Fatal(err)
	}
	h := &harness{tools: &fakeTools{t: t, team: team, appDir: "/products"}, project: project, dir: t.TempDir()}
	flushed := 0
	relay := NewRelay(agreement(), h.tools, "/workspace", project, func() error { flushed++; return nil }, h.dir)
	h.server = httptest.NewServer(Handler(relay, func(e Event) error { h.events = append(h.events, e); return nil }))
	t.Cleanup(h.server.Close)
	return h
}

// post answers the status and the lines of the answer.
func (h *harness) post(t *testing.T, op string, req Request) (int, []map[string]json.RawMessage) {
	body, _ := json.Marshal(req)
	res, err := http.Post(h.server.URL+"/"+op, "application/json", strings.NewReader(string(body)))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var lines []map[string]json.RawMessage
	scanner := bufio.NewScanner(res.Body)
	for scanner.Scan() {
		var line map[string]json.RawMessage
		if err := json.Unmarshal(scanner.Bytes(), &line); err != nil {
			t.Fatalf("%s: %v", scanner.Text(), err)
		}
		lines = append(lines, line)
	}
	return res.StatusCode, lines
}

func result(t *testing.T, lines []map[string]json.RawMessage) Result {
	var r Result
	if err := json.Unmarshal(lines[len(lines)-1]["result"], &r); err != nil {
		t.Fatalf("last line %v: %v", lines[len(lines)-1], err)
	}
	return r
}

func TestTestStreamsTheLogAndHandsOverTheAttachments(t *testing.T) {
	h := newHarness(t)
	status, lines := h.post(t, "test", Request{Project: "/workspace/ios/App.xcodeproj", Scheme: "App", Destination: "platform=iOS Simulator,name=iPhone 16", OnlyTesting: []string{"AppUITests"}})
	if status != http.StatusOK {
		t.Fatalf("status %d: %v", status, lines)
	}
	if string(lines[0]["log"]) != `"running test"` {
		t.Errorf("first line %v", lines[0])
	}
	r := result(t, lines)
	if !r.OK || string(r.Summary) != `{"result":"Passed","totalTestCount":1}` || len(r.Attachments) != 1 {
		t.Fatalf("result %+v", r)
	}
	test := h.tools.calls[0]
	for _, want := range []string{"xcodebuild test -project " + filepath.Join(h.project, "ios", "App.xcodeproj"), "-derivedDataPath " + filepath.Join(h.dir, "DerivedData"), "-only-testing:AppUITests"} {
		if !strings.Contains(test, want) {
			t.Errorf("%q lacks %q", test, want)
		}
	}
	if strings.Contains(test, "-allowProvisioningUpdates") || strings.Contains(strings.Join(h.tools.calls, "\n"), "-showBuildSettings") {
		t.Errorf("a simulator test was treated as signed: %v", h.tools.calls)
	}
	res, err := http.Get(h.server.URL + "/attachments/" + r.Run + "/shot.png")
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if string(data) != "png" {
		t.Errorf("attachment %q", data)
	}
	for _, bad := range []string{"/attachments/" + r.Run + "/..%2Fx", "/attachments/x/shot.png"} {
		res, err := http.Get(h.server.URL + bad)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode == http.StatusOK {
			t.Errorf("%s served", bad)
		}
	}
	if len(h.events) != 0 {
		t.Errorf("a simulator test was recorded: %v", h.events)
	}
}

func TestAFailingTestAnswersItsSummary(t *testing.T) {
	h := newHarness(t)
	h.tools.failTest = true
	_, lines := h.post(t, "test", Request{Project: "/workspace/ios/App.xcodeproj", Scheme: "App", Destination: "platform=iOS Simulator,name=iPhone 16"})
	r := result(t, lines)
	if r.OK || r.Error == "" || r.Summary == nil {
		t.Fatalf("result %+v", r)
	}
}

func TestRefusalsAreAnsweredBeforeAnythingRuns(t *testing.T) {
	h := newHarness(t)
	for name, req := range map[string]Request{
		"outside the workspace": {Project: "/etc/App.xcodeproj", Scheme: "App", Destination: "platform=iOS Simulator,name=x"},
		"up and out":            {Project: "/workspace/../etc", Scheme: "App", Destination: "platform=iOS Simulator,name=x"},
		"not synced":            {Project: "/workspace/Other.xcodeproj", Scheme: "App", Destination: "platform=iOS Simulator,name=x"},
	} {
		status, lines := h.post(t, "build", req)
		if status != http.StatusForbidden {
			t.Errorf("%s: %d %v", name, status, lines)
		}
	}
	if err := os.Symlink("/etc", filepath.Join(h.project, "out")); err != nil {
		t.Fatal(err)
	}
	if status, _ := h.post(t, "build", Request{Project: "/workspace/out", Scheme: "App", Destination: "platform=iOS Simulator,name=x"}); status != http.StatusForbidden {
		t.Errorf("a symlink out of the project: %d", status)
	}
	h.tools.team = "ZZZZZ99999"
	status, lines := h.post(t, "build", Request{Project: "/workspace/ios/App.xcodeproj", Scheme: "App", Destination: "platform=macOS"})
	if status != http.StatusForbidden || !strings.Contains(string(lines[0]["error"]), "ZZZZZ99999") {
		t.Errorf("another team: %d %v", status, lines)
	}
	for _, call := range h.tools.calls {
		if !strings.Contains(call, "-showBuildSettings") {
			t.Errorf("ran %s", call)
		}
	}
}

func TestInstallSignsForTheAgreedTeamAndIsRecorded(t *testing.T) {
	h := newHarness(t)
	status, lines := h.post(t, "install", Request{Project: "/workspace/ios/App.xcodeproj", Scheme: "App", Device: device, Settings: []string{"CONFIGURATION=Debug"}})
	if status != http.StatusOK || !result(t, lines).OK {
		t.Fatalf("%d %v", status, lines)
	}
	calls := strings.Join(h.tools.calls, "\n")
	for _, want := range []string{"-destination platform=iOS,id=" + device, "-allowProvisioningUpdates", "xcrun devicectl device install app --device " + device + " /products/App.app"} {
		if !strings.Contains(calls, want) {
			t.Errorf("calls lack %q:\n%s", want, calls)
		}
	}
	if len(h.events) != 1 || h.events[0].Operation != "install" || h.events[0].Destination != "device "+device || h.events[0].Result != "ok" {
		t.Errorf("events %+v", h.events)
	}
}

func TestAnArchiveStaysOnTheHostAndIsExportedAsArchived(t *testing.T) {
	h := newHarness(t)
	_, lines := h.post(t, "archive", Request{Project: "/workspace/ios/App.xcodeproj", Scheme: "App", Destination: "generic/platform=iOS", Settings: []string{"CURRENT_PROJECT_VERSION=7"}})
	r := result(t, lines)
	if !r.OK || r.Archive == "" || len(r.Bundles) != 1 || r.Bundles[0] != (Bundle{Path: "Applications/App.app", ID: "org.example.app", Version: "1.2", Build: "7"}) {
		t.Fatalf("result %+v", r)
	}
	if _, err := os.Stat(filepath.Join(h.dir, "archives", r.Archive+".xcarchive")); err != nil {
		t.Error(err)
	}
	_, lines = h.post(t, "upload", Request{Archive: r.Archive})
	if !result(t, lines).OK {
		t.Fatalf("upload %v", lines)
	}
	options, err := filepath.Glob(filepath.Join(h.dir, "exports", r.Archive+"-*", "ExportOptions.plist"))
	if err != nil || len(options) != 1 {
		t.Fatalf("%v %v", options, err)
	}
	data, _ := os.ReadFile(options[0])
	for _, want := range []string{"<string>upload</string>", "<key>manageAppVersionAndBuildNumber</key><false/>"} {
		if !strings.Contains(string(data), want) {
			t.Errorf("export options lack %s", want)
		}
	}
	if len(h.events) != 2 || h.events[0].Operation != "archive" || h.events[1].Operation != "upload" || h.events[1].Archive != r.Archive || len(h.events[1].Bundles) != 1 {
		t.Errorf("events %+v", h.events)
	}
	if status, _ := h.post(t, "upload", Request{Archive: "20260101-000000-00000000"}); status != http.StatusForbidden {
		t.Errorf("an archive that is not there: %d", status)
	}
	// An archive signed for a team the agreement no longer names stays.
	h.tools.team = "ZZZZZ99999"
	if status, lines := h.post(t, "upload", Request{Archive: r.Archive}); status != http.StatusForbidden {
		t.Errorf("an archive of another team: %d %v", status, lines)
	}
}

// A Relay made again when the daemon rereads the config waits for the
// operation the earlier one is running.
func TestOperationsOfOneProjectRunOneAtATimeAcrossRelays(t *testing.T) {
	dir := t.TempDir()
	first := NewRelay(agreement(), nil, "/workspace", t.TempDir(), nil, dir)
	second := NewRelay(agreement(), nil, "/workspace", t.TempDir(), nil, dir)
	unlock := first.lock()
	acquired := make(chan struct{})
	go func() { second.lock()(); close(acquired) }()
	select {
	case <-acquired:
		t.Fatal("the second relay ran while the first held the project")
	case <-time.After(50 * time.Millisecond):
	}
	unlock()
	<-acquired
}

func TestASignedBuildIsRecorded(t *testing.T) {
	h := newHarness(t)
	status, lines := h.post(t, "build", Request{Project: "/workspace/ios/App.xcodeproj", Scheme: "App", Destination: "platform=iOS,id=" + device})
	if status != http.StatusOK || !result(t, lines).OK {
		t.Fatalf("%d %v", status, lines)
	}
	if len(h.events) != 1 || h.events[0].Operation != "build" || h.events[0].Result != "ok" {
		t.Errorf("events %+v", h.events)
	}
}

func TestDevicesAreThePhysicalOnes(t *testing.T) {
	h := newHarness(t)
	res, err := http.Get(h.server.URL + "/devices")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var listed struct{ Devices []Device }
	if err := json.NewDecoder(res.Body).Decode(&listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Devices) != 1 || listed.Devices[0].UDID != device || !listed.Devices[0].Agreed {
		t.Errorf("devices %+v", listed.Devices)
	}
}

func TestATestCanStartFromAFreshAppWithTheSchemesOptions(t *testing.T) {
	h := newHarness(t)
	if err := os.WriteFile(filepath.Join(h.project, "ios", "UITesting.xcconfig"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	status, lines := h.post(t, "test", Request{
		Project: "/workspace/ios/App.xcodeproj", Scheme: "App", Destination: "platform=iOS Simulator,name=iPhone 16,OS=latest",
		Parallel: "no", SkipTesting: []string{"AppUITests/Slow"}, TestPlan: "UI", XCConfig: "/workspace/ios/UITesting.xcconfig",
		Uninstall: []string{"org.example.app", "org.example.other"},
	})
	if status != http.StatusOK || !result(t, lines).OK {
		t.Fatalf("%d %v", status, lines)
	}
	calls := strings.Join(h.tools.calls, "\n")
	for _, want := range []string{
		"xcrun simctl bootstatus NEW -b",
		"xcrun simctl uninstall NEW org.example.app",
		"-xcconfig " + filepath.Join(h.project, "ios", "UITesting.xcconfig"),
		"-skip-testing:AppUITests/Slow -testPlan UI -parallel-testing-enabled NO",
	} {
		if !strings.Contains(calls, want) {
			t.Errorf("calls lack %q:\n%s", want, calls)
		}
	}
	if strings.Contains(calls, "org.example.other") && strings.Contains(calls, "uninstall NEW org.example.other") {
		t.Errorf("an app that is not there was uninstalled:\n%s", calls)
	}
	if strings.Index(calls, "simctl uninstall") > strings.Index(calls, "xcodebuild test") {
		t.Errorf("the app was taken off after the test:\n%s", calls)
	}
	for name, req := range map[string]Request{
		"on a device":   {Project: "/workspace/ios/App.xcodeproj", Scheme: "App", Destination: "platform=iOS,id=" + device, Uninstall: []string{"org.example.app"}},
		"bad parallel":  {Project: "/workspace/ios/App.xcodeproj", Scheme: "App", Destination: "platform=iOS Simulator,name=iPhone 16", Parallel: "maybe"},
		"no simulator":  {Project: "/workspace/ios/App.xcodeproj", Scheme: "App", Destination: "platform=iOS Simulator,name=iPhone 99", Uninstall: []string{"org.example.app"}},
		"xcconfig away": {Project: "/workspace/ios/App.xcodeproj", Scheme: "App", Destination: "platform=iOS Simulator,name=iPhone 16", XCConfig: "/etc/x.xcconfig"},
	} {
		if status, lines := h.post(t, "test", req); status != http.StatusForbidden {
			t.Errorf("%s: %d %v", name, status, lines)
		}
	}
}
