//go:build e2e

package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestXcodeBuildsTheSyncedProjectOnTheHost guards the Xcode relay: the
// agent's edit in the VM is what the host's xcodebuild builds, a test run
// hands back its log, its summary and its screenshots, an install and an
// archive and its upload go through and are in the audit log while a
// build would sign for a team the human did not agree to is refused before
// it runs, and `isotty down` takes the host's build output away. Xcode is a
// stand-in on the host's PATH that records how it was called.
func TestXcodeBuildsTheSyncedProjectOnTheHost(t *testing.T) {
	h := newHarness(t)
	here, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	calls := filepath.Join(h.root, "xcode-calls.log")
	for i, e := range h.env {
		if strings.HasPrefix(e, "PATH=") {
			h.env[i] = "PATH=" + filepath.Join(here, "fake-xcode") + string(os.PathListSeparator) + strings.TrimPrefix(e, "PATH=")
		}
	}
	// Where the build output is kept, so the test can look.
	temporary := filepath.Join(h.root, "tmp")
	if err := os.Mkdir(temporary, 0o700); err != nil {
		t.Fatal(err)
	}
	h.env = append(h.env, "ISOTTY_FAKE_XCODE_CALLS="+calls, "TMPDIR="+temporary)
	const team, device = "ABCDE12345", "00008110-001234560E12801E"
	ios := filepath.Join(h.project, "ios")
	if err := os.MkdirAll(filepath.Join(ios, "App.xcodeproj"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"App.xcodeproj/project.pbxproj": "DEVELOPMENT_TEAM = " + team + ";\n",
		"App.swift":                     "struct App {}\n",
	} {
		if err := os.WriteFile(filepath.Join(ios, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	h.isotty("host", "xcode", "enable", "--allow", "test", "--allow", "install", "--allow", "upload",
		"--destination", "simulator", "--destination", "device", "--device", device, "--team", team)
	if out := h.isotty("host", "xcode", "show"); !strings.Contains(out, "* "+device+"  phone") {
		t.Fatalf("show does not mark the agreed device:\n%s", out)
	}
	h.isotty("up", "--no-attach")
	h.waitForGateway()

	if out := h.mustVM("isotty-xcode status"); !strings.Contains(out, "Xcode 26.0") || !strings.Contains(out, "iPhone 17") {
		t.Fatalf("status in the VM:\n%s", out)
	}

	// The agent's edit is what is built.
	h.mustVM("echo 'struct Edited {}' > /workspace/ios/App.swift")
	out := h.mustVM(`cd /workspace/ios && isotty-xcode test --project App.xcodeproj --scheme App --destination "platform=iOS Simulator,name=iPhone 17" --only-testing AppUITests --parallel-testing no --uninstall org.example.app`)
	for _, want := range []string{"** TEST SUCCEEDED **", `"totalTestCount": 2`, "attachments (1): /tmp/isotty-xcode/", "log: /tmp/isotty-xcode/"} {
		if !strings.Contains(out, want) {
			t.Fatalf("test in the VM lacks %q:\n%s", want, out)
		}
	}
	if log := h.mustVM("cat /tmp/isotty-xcode/*-test.log"); !strings.Contains(log, "Compiling struct Edited {}") {
		t.Fatalf("the host did not build the VM's edit:\n%s", log)
	}
	if shot := h.mustVM("cat /tmp/isotty-xcode/*/launch.png"); !strings.Contains(shot, "PNG screenshot") {
		t.Fatalf("screenshot %q", shot)
	}

	out = h.mustVM("cd /workspace/ios && isotty-xcode install --project App.xcodeproj --scheme App --device " + device)
	if !strings.Contains(out, "log: ") {
		t.Fatalf("install:\n%s", out)
	}
	out = h.mustVM("cd /workspace/ios && isotty-xcode archive --project App.xcodeproj --scheme App --destination generic/platform=iOS --setting CURRENT_PROJECT_VERSION=3")
	if !strings.Contains(out, "Applications/App.app: org.example.app 1.0 (3)") {
		t.Fatalf("archive:\n%s", out)
	}
	archive := strings.TrimSpace(strings.SplitN(strings.SplitN(out, "archive: ", 2)[1], "\n", 2)[0])
	h.mustVM("isotty-xcode upload " + archive)

	recorded, err := os.ReadFile(calls)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"-only-testing:AppUITests -parallel-testing-enabled NO",
		"xcrun simctl uninstall SIM-17 org.example.app",
		"-destination platform=iOS,id=" + device,
		"xcrun devicectl device install app --device " + device,
		"CURRENT_PROJECT_VERSION=3 -allowProvisioningUpdates -archivePath",
		"xcodebuild -exportArchive -archivePath",
		"caffeinate -i -w ",
	} {
		if !strings.Contains(string(recorded), want) {
			t.Fatalf("xcode calls lack %q:\n%s", want, recorded)
		}
	}
	events := h.mustVM("sudo cat /var/log/isotty/events.jsonl")
	for _, want := range []string{`"type":"xcode-install"`, `"type":"xcode-archive"`, `"type":"xcode-upload"`, `"archive":"` + archive + `"`, `"bundles":"org.example.app 1.0 (3)"`} {
		if !strings.Contains(events, want) {
			t.Fatalf("audit log lacks %s:\n%s", want, events)
		}
	}

	// A team the human did not agree to is refused before xcodebuild builds.
	h.mustVM("sed -i 's/" + team + "/ZZZZZ99999/' /workspace/ios/App.xcodeproj/project.pbxproj")
	before := len(recorded)
	if out, err := h.vm("cd /workspace/ios && isotty-xcode install --project App.xcodeproj --scheme App --device " + device); err == nil || !strings.Contains(out, "team ZZZZZ99999") {
		t.Fatalf("install for another team: %v\n%s", err, out)
	}
	// Reading the build settings, which names the team, is not a build.
	recorded, _ = os.ReadFile(calls)
	for _, call := range strings.Split(string(recorded[before:]), "\n") {
		if strings.HasPrefix(call, "xcodebuild build ") && !strings.Contains(call, "-showBuildSettings") {
			t.Fatalf("xcodebuild built for another team:\n%s", recorded[before:])
		}
	}
	// So is a kind of destination outside the agreement.
	if out, err := h.vm(`cd /workspace/ios && isotty-xcode test --project App.xcodeproj --scheme App --destination platform=macOS`); err == nil || !strings.Contains(out, "macos destinations are not ones") {
		t.Fatalf("test on the Mac: %v\n%s", err, out)
	}

	kept, err := filepath.Glob(filepath.Join(temporary, "isotty-*", "xcode", h.projectHash()))
	if err != nil || len(kept) != 1 {
		t.Fatalf("the build output is not in the temporary directory: %v %v", kept, err)
	}
	buildOutput := kept[0]
	if _, err := os.Stat(filepath.Join(buildOutput, "archives", archive+".xcarchive")); err != nil {
		t.Fatalf("the archive is not kept on the host: %v", err)
	}
	h.isotty("down")
	if _, err := os.Stat(buildOutput); !os.IsNotExist(err) {
		t.Fatalf("`isotty down` left the build output: %v", err)
	}
}
