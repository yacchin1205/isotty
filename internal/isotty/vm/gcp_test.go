package vmcfg

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestLoadVMConfigNormalizesGCPDefaults(t *testing.T) {
	projectDir := t.TempDir()
	configDir := filepath.Join(projectDir, ".isotty")
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		t.Fatalf("create config dir: %v", err)
	}
	content := "provider: gcp\ngcp:\n  machine_type: e2-standard-8\n  boot_disk_size: 200GB\n  image_family: ubuntu-2404-lts-amd64\n  image_project: ubuntu-os-cloud\n"
	if err := os.WriteFile(filepath.Join(configDir, "vm.yaml"), []byte(content), 0o644); err != nil {
		t.Fatalf("write vm.yaml: %v", err)
	}

	cfg, err := Load(projectDir)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.GCP.MachineType == nil || *cfg.GCP.MachineType != "e2-standard-8" {
		t.Fatalf("MachineType = %v, want e2-standard-8", cfg.GCP.MachineType)
	}
	if cfg.GCP.BootDiskSize == nil || *cfg.GCP.BootDiskSize != "200GB" {
		t.Fatalf("BootDiskSize = %v, want 200GB", cfg.GCP.BootDiskSize)
	}
	if cfg.GCP.ImageFamily == nil || *cfg.GCP.ImageFamily != "ubuntu-2404-lts-amd64" {
		t.Fatalf("ImageFamily = %v", cfg.GCP.ImageFamily)
	}
	if cfg.GCP.ImageProject == nil || *cfg.GCP.ImageProject != "ubuntu-os-cloud" {
		t.Fatalf("ImageProject = %v", cfg.GCP.ImageProject)
	}
}

func TestLoadVMConfigFailsOnEmptyMachineType(t *testing.T) {
	projectDir := t.TempDir()
	configDir := filepath.Join(projectDir, ".isotty")
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		t.Fatalf("create config dir: %v", err)
	}
	content := "provider: gcp\ngcp:\n  machine_type: \"\"\n"
	if err := os.WriteFile(filepath.Join(configDir, "vm.yaml"), []byte(content), 0o644); err != nil {
		t.Fatalf("write vm.yaml: %v", err)
	}

	if _, err := Load(projectDir); err == nil {
		t.Fatal("Load() should fail on empty gcp.machine_type")
	}
}

func TestLoadVMConfigFailsOnMissingProvider(t *testing.T) {
	projectDir := t.TempDir()
	configDir := filepath.Join(projectDir, ".isotty")
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		t.Fatalf("create config dir: %v", err)
	}
	content := "gcp:\n  machine_type: e2-standard-8\n"
	if err := os.WriteFile(filepath.Join(configDir, "vm.yaml"), []byte(content), 0o644); err != nil {
		t.Fatalf("write vm.yaml: %v", err)
	}

	if _, err := Load(projectDir); err == nil {
		t.Fatal("Load() should fail on missing provider")
	}
}

func TestLoadVMConfigFailsOnEmptyProvider(t *testing.T) {
	projectDir := t.TempDir()
	configDir := filepath.Join(projectDir, ".isotty")
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		t.Fatalf("create config dir: %v", err)
	}
	content := "provider: \"\"\n"
	if err := os.WriteFile(filepath.Join(configDir, "vm.yaml"), []byte(content), 0o644); err != nil {
		t.Fatalf("write vm.yaml: %v", err)
	}

	if _, err := Load(projectDir); err == nil {
		t.Fatal("Load() should fail on empty provider")
	}
}

func TestLoadVMConfigFailsOnUnsupportedProvider(t *testing.T) {
	projectDir := t.TempDir()
	configDir := filepath.Join(projectDir, ".isotty")
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		t.Fatalf("create config dir: %v", err)
	}
	content := "provider: aws\n"
	if err := os.WriteFile(filepath.Join(configDir, "vm.yaml"), []byte(content), 0o644); err != nil {
		t.Fatalf("write vm.yaml: %v", err)
	}

	if _, err := Load(projectDir); err == nil {
		t.Fatal("Load() should fail on unsupported provider")
	}
}

func TestLoadVMConfigPreservesExplicitValues(t *testing.T) {
	projectDir := t.TempDir()
	configDir := filepath.Join(projectDir, ".isotty")
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		t.Fatalf("create config dir: %v", err)
	}
	content := "provider: gcp\ngcp:\n  machine_type: e2-standard-8\n"
	if err := os.WriteFile(filepath.Join(configDir, "vm.yaml"), []byte(content), 0o644); err != nil {
		t.Fatalf("write vm.yaml: %v", err)
	}

	cfg, err := Load(projectDir)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Provider != "gcp" {
		t.Fatalf("cfg.Provider = %q, want gcp", cfg.Provider)
	}
	if cfg.GCP.MachineType == nil || *cfg.GCP.MachineType != "e2-standard-8" {
		t.Fatalf("cfg.GCP.MachineType = %v", cfg.GCP.MachineType)
	}
}

func TestLoadVMConfigDefaultsWhenFileMissing(t *testing.T) {
	projectDir := t.TempDir()

	cfg, err := Load(projectDir)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Provider != "gcp" {
		t.Fatalf("cfg.Provider = %q, want gcp", cfg.Provider)
	}
	if cfg.GCP.MachineType == nil || *cfg.GCP.MachineType != defaultGCPMachineType {
		t.Fatalf("cfg.GCP.MachineType = %v, want %q", cfg.GCP.MachineType, defaultGCPMachineType)
	}
	if cfg.GCP.BootDiskSize == nil || *cfg.GCP.BootDiskSize != defaultGCPDiskSize {
		t.Fatalf("cfg.GCP.BootDiskSize = %v, want %q", cfg.GCP.BootDiskSize, defaultGCPDiskSize)
	}
	if cfg.GCP.ImageFamily == nil || *cfg.GCP.ImageFamily != defaultGCPImageFamily {
		t.Fatalf("cfg.GCP.ImageFamily = %v, want %q", cfg.GCP.ImageFamily, defaultGCPImageFamily)
	}
	if cfg.GCP.ImageProject == nil || *cfg.GCP.ImageProject != defaultGCPImageProject {
		t.Fatalf("cfg.GCP.ImageProject = %v, want %q", cfg.GCP.ImageProject, defaultGCPImageProject)
	}
}

func TestRunGCPShow(t *testing.T) {
	projectDir := t.TempDir()
	cfg := GCPConfig{
		MachineType:  stringPointer("e2-standard-8"),
		BootDiskSize: stringPointer("200GB"),
		ImageFamily:  stringPointer("ubuntu-2404-lts-amd64"),
		ImageProject: stringPointer("ubuntu-os-cloud"),
	}
	if err := SetGCPVMConfig(projectDir, cfg); err != nil {
		t.Fatalf("SetGCPVMConfig() error = %v", err)
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	if err := RunGCP(projectDir, []string{"show"}, &stdout, &stderr); err != nil {
		t.Fatalf("RunGCP(show) error = %v", err)
	}

	output := stdout.String()
	if !strings.Contains(output, "machine_type: e2-standard-8") {
		t.Fatalf("output = %q, want machine_type", output)
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want empty", stderr.String())
	}
}

func TestRunGCPSet(t *testing.T) {
	projectDir := t.TempDir()
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	if err := RunGCP(projectDir, []string{"set", "--machine-type", "e2-standard-8", "--boot-disk-size", "200GB"}, &stdout, &stderr); err != nil {
		t.Fatalf("RunGCP(set) error = %v", err)
	}

	vmConfig, err := Load(projectDir)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if *vmConfig.GCP.MachineType != "e2-standard-8" {
		t.Fatalf("MachineType = %q, want e2-standard-8", *vmConfig.GCP.MachineType)
	}
	if *vmConfig.GCP.BootDiskSize != "200GB" {
		t.Fatalf("BootDiskSize = %q, want 200GB", *vmConfig.GCP.BootDiskSize)
	}
}

func TestCreateInstanceBuildsExpectedCommand(t *testing.T) {
	var gotDebug bool
	var gotArgs []string
	originalRunGcloud := runGcloud
	runGcloud = func(debug bool, args ...string) error {
		gotDebug = debug
		gotArgs = append([]string(nil), args...)
		return nil
	}
	t.Cleanup(func() { runGcloud = originalRunGcloud })

	err := CreateGCPInstance(GCPInstanceSpec{
		ProjectID:    "demo-project",
		Zone:         "us-central1-f",
		ProjectHash:  "abc123",
		MachineType:  "e2-standard-4",
		BootDiskSize: "50GB",
		ImageFamily:  "ubuntu-2404-lts-amd64",
		ImageProject: "ubuntu-os-cloud",
	}, "isotty-abc123", true)
	if err != nil {
		t.Fatalf("CreateGCPInstance() error = %v", err)
	}
	if !gotDebug {
		t.Fatalf("got debug=%v", gotDebug)
	}
	joined := strings.Join(gotArgs, " ")
	if !strings.Contains(joined, "compute instances create isotty-abc123") {
		t.Fatalf("args = %v", gotArgs)
	}
	if !strings.Contains(joined, "--machine-type e2-standard-4") {
		t.Fatalf("args = %v", gotArgs)
	}
	if !strings.Contains(joined, "--labels app=isotty,project_hash=abc123,backend=vm") {
		t.Fatalf("args = %v", gotArgs)
	}
	if !strings.Contains(joined, "--metadata isotty-workspace-path=/workspace,isotty-project-hash=abc123") {
		t.Fatalf("args = %v", gotArgs)
	}
	if !strings.Contains(joined, "--no-service-account --no-scopes") {
		t.Fatalf("args = %v, want no service account and no scopes", gotArgs)
	}
}

func TestInstanceStatusTreatsNotFoundAsAbsent(t *testing.T) {
	originalCaptureGcloud := captureGcloud
	originalGcloudExitCode := gcloudExitCode
	captureGcloud = func(args ...string) (string, error) {
		return "", errors.New("instance was not found")
	}
	gcloudExitCode = func(err error) int { return 1 }
	t.Cleanup(func() {
		captureGcloud = originalCaptureGcloud
		gcloudExitCode = originalGcloudExitCode
	})

	status, err := GCPInstanceStatus("demo-project", "us-central1-f", "isotty-abc123")
	if err != nil {
		t.Fatalf("GCPInstanceStatus() error = %v", err)
	}
	if status != "" {
		t.Fatalf("GCPInstanceStatus() = %q, want empty", status)
	}
}

func TestInstanceStatusReportsWhatGcloudPrints(t *testing.T) {
	originalCaptureGcloud := captureGcloud
	var gotArgs []string
	captureGcloud = func(args ...string) (string, error) {
		gotArgs = append([]string(nil), args...)
		return "TERMINATED\n", nil
	}
	t.Cleanup(func() { captureGcloud = originalCaptureGcloud })

	status, err := GCPInstanceStatus("demo-project", "us-central1-f", "isotty-abc123")
	if err != nil {
		t.Fatalf("GCPInstanceStatus() error = %v", err)
	}
	if status != GCPStatusTerminated {
		t.Fatalf("GCPInstanceStatus() = %q, want TERMINATED", status)
	}
	if joined := strings.Join(gotArgs, " "); !strings.Contains(joined, "instances describe isotty-abc123") || !strings.Contains(joined, "--format=value(status)") {
		t.Fatalf("args = %v", gotArgs)
	}
}

func TestStopAndStartInstanceBuildExpectedCommands(t *testing.T) {
	var commands []string
	originalRunGcloud := runGcloud
	runGcloud = func(debug bool, args ...string) error {
		commands = append(commands, strings.Join(args, " "))
		return nil
	}
	t.Cleanup(func() { runGcloud = originalRunGcloud })

	conn := GCPConnection{ProjectID: "demo-project", Zone: "us-central1-f", InstanceName: "isotty-abc123"}
	if err := StopGCPInstance(conn, false); err != nil {
		t.Fatalf("StopGCPInstance() error = %v", err)
	}
	if err := StartGCPInstance(conn, false); err != nil {
		t.Fatalf("StartGCPInstance() error = %v", err)
	}
	want := []string{
		"compute instances stop isotty-abc123 --quiet --project demo-project --zone us-central1-f",
		"compute instances start isotty-abc123 --quiet --project demo-project --zone us-central1-f",
	}
	if strings.Join(commands, "\n") != strings.Join(want, "\n") {
		t.Fatalf("commands = %q, want %q", commands, want)
	}
}

func TestFormatAndParseGCPID(t *testing.T) {
	value := FormatGCPID("demo-project", "us-central1-f", "isotty-abc123")
	if value != "gcp:demo-project:us-central1-f:isotty-abc123" {
		t.Fatalf("FormatGCPID() = %q", value)
	}
	target, err := ParseGCPID(value)
	if err != nil {
		t.Fatalf("ParseGCPID() error = %v", err)
	}
	if target.InstanceName != "isotty-abc123" {
		t.Fatalf("target = %#v", target)
	}
}

func TestGetGCPWorkspacePath(t *testing.T) {
	originalCaptureGcloud := captureGcloud
	captureGcloud = func(args ...string) (string, error) {
		return "/workspace\n", nil
	}
	t.Cleanup(func() { captureGcloud = originalCaptureGcloud })

	workspacePath, err := GetGCPWorkspacePath(GCPConnection{
		ProjectID:    "demo-project",
		Zone:         "us-central1-f",
		InstanceName: "isotty-abc123",
	})
	if err != nil {
		t.Fatalf("GetGCPWorkspacePath() error = %v", err)
	}
	if workspacePath != "/workspace" {
		t.Fatalf("workspacePath = %q", workspacePath)
	}
}

func TestGetGCPProjectHash(t *testing.T) {
	originalCaptureGcloud := captureGcloud
	captureGcloud = func(args ...string) (string, error) {
		return "abc123\n", nil
	}
	t.Cleanup(func() { captureGcloud = originalCaptureGcloud })

	projectHash, err := GetGCPProjectHash(GCPConnection{
		ProjectID:    "demo-project",
		Zone:         "us-central1-f",
		InstanceName: "isotty-abc123",
	})
	if err != nil {
		t.Fatalf("GetGCPProjectHash() error = %v", err)
	}
	if projectHash != "abc123" {
		t.Fatalf("projectHash = %q", projectHash)
	}
}

func TestFetchGCPProjectFile(t *testing.T) {
	originalCaptureGcloud := captureGcloud
	captureGcloud = func(args ...string) (string, error) {
		joined := strings.Join(args, " ")
		switch {
		case strings.Contains(joined, "metadata.items.isotty-workspace-path"):
			return "/workspace\n", nil
		case strings.Contains(joined, `cat "/workspace/.isotty/forward.yaml"`):
			return "forwards:\n  web:\n    local_port: 8080\n    remote_port: 8080\n", nil
		default:
			return "", errors.New("unexpected command")
		}
	}
	t.Cleanup(func() { captureGcloud = originalCaptureGcloud })

	data, err := FetchGCPProjectFile(GCPConnection{
		ProjectID:    "demo-project",
		Zone:         "us-central1-f",
		InstanceName: "isotty-abc123",
	}, ".isotty/forward.yaml")
	if err != nil {
		t.Fatalf("FetchGCPProjectFile() error = %v", err)
	}
	if !strings.Contains(string(data), "local_port: 8080") {
		t.Fatalf("data = %q", string(data))
	}
}

func TestListGCPInstances(t *testing.T) {
	originalCaptureGcloud := captureGcloud
	var gotArgs []string
	captureGcloud = func(args ...string) (string, error) {
		gotArgs = args
		return "isotty-abc123\tus-central1-f\tRUNNING\t\nisotty-def456\tasia-northeast1-b\tTERMINATED\t\nisotty-abc123-web\tus-central1-f\tRUNNING\tisotty-abc123\n", nil
	}
	t.Cleanup(func() { captureGcloud = originalCaptureGcloud })

	instances, err := ListGCPInstances("demo-project")
	if err != nil {
		t.Fatalf("ListGCPInstances() error = %v", err)
	}
	want := []GCPInstance{
		{Name: "isotty-abc123", Zone: "us-central1-f", Status: "RUNNING"},
		{Name: "isotty-def456", Zone: "asia-northeast1-b", Status: "TERMINATED"},
		{Name: "isotty-abc123-web", Zone: "us-central1-f", Status: "RUNNING", Parent: "isotty-abc123"},
	}
	if !reflect.DeepEqual(instances, want) {
		t.Fatalf("instances = %#v, want %#v", instances, want)
	}
	if !slices.Contains(gotArgs, "--filter=labels.app=isotty") || !slices.Contains(gotArgs, "demo-project") {
		t.Fatalf("args = %v, want the isotty label filter and the project", gotArgs)
	}
}

func TestListGCPInstancesWithNone(t *testing.T) {
	originalCaptureGcloud := captureGcloud
	captureGcloud = func(args ...string) (string, error) { return "", nil }
	t.Cleanup(func() { captureGcloud = originalCaptureGcloud })

	instances, err := ListGCPInstances("demo-project")
	if err != nil {
		t.Fatalf("ListGCPInstances() error = %v", err)
	}
	if len(instances) != 0 {
		t.Fatalf("instances = %#v, want none", instances)
	}
}

func TestDiskSizeGBReadsWhatGcloudTakes(t *testing.T) {
	for in, want := range map[string]int{"50GB": 50, "200gb": 200, "100": 100, "1TB": 1024} {
		if got, err := DiskSizeGB(in); err != nil || got != want {
			t.Errorf("DiskSizeGB(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, in := range []string{"", "GB", "-5GB", "10MB"} {
		if _, err := DiskSizeGB(in); err == nil {
			t.Errorf("DiskSizeGB(%q) took it", in)
		}
	}
}

// The boot disk is read from the instance, and grown by its own name.
func TestBootDiskIsReadAndResizedByName(t *testing.T) {
	originalCaptureGcloud, originalRunGcloud := captureGcloud, runGcloud
	t.Cleanup(func() { captureGcloud, runGcloud = originalCaptureGcloud, originalRunGcloud })
	captureGcloud = func(args ...string) (string, error) {
		return "isotty-abc123\t50\n", nil
	}
	var resized []string
	runGcloud = func(debug bool, args ...string) error {
		resized = append([]string(nil), args...)
		return nil
	}
	conn := GCPConnection{ProjectID: "demo-project", Zone: "us-central1-f", InstanceName: "isotty-abc123"}
	disk, size, err := GCPBootDisk(conn)
	if err != nil || disk != "isotty-abc123" || size != 50 {
		t.Fatalf("GCPBootDisk() = %q, %d, %v", disk, size, err)
	}
	if err := ResizeGCPDisk(conn, disk, 200, false); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(resized, " "); got != "compute disks resize isotty-abc123 --quiet --project demo-project --zone us-central1-f --size 200GB" {
		t.Fatalf("resize ran gcloud %s", got)
	}
}
