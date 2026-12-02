package vmcfg

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	interactive "github.com/yazawa/isotty/internal/isotty/interactive"
)

const (
	defaultGCPMachineType  = "e2-standard-4"
	defaultGCPDiskSize     = "50GB"
	defaultGCPImageProject = "ubuntu-os-cloud"
	defaultGCPImageFamily  = "ubuntu-2404-lts-amd64"
	// A child VM starts from the same image and disk size as a VM with no
	// vm.yaml does.
	DefaultChildDiskSize      = defaultGCPDiskSize
	DefaultChildImageProject  = defaultGCPImageProject
	DefaultChildImageFamily   = defaultGCPImageFamily
	defaultGCPWorkspacePath   = "/workspace"
	gcpWorkspaceMetadataKey   = "isotty-workspace-path"
	gcpProjectHashMetadataKey = "isotty-project-hash"
)

type GCPConfig struct {
	MachineType  *string `json:"machine_type"`
	BootDiskSize *string `json:"boot_disk_size"`
	ImageFamily  *string `json:"image_family"`
	ImageProject *string `json:"image_project"`
}

type GCPInstanceSpec struct {
	ProjectID    string
	Zone         string
	ProjectHash  string
	MachineType  string
	BootDiskSize string
	ImageFamily  string
	ImageProject string
}

type GCPConnection struct {
	ProjectID     string
	Zone          string
	InstanceName  string
	User          string
	SSHConfigPath string
}

type GCPID struct {
	ProjectID    string
	Zone         string
	InstanceName string
}

func normalizeGCPVMConfig(cfg VMConfig) (VMConfig, error) {
	gcp := cfg.GCP
	if gcp.MachineType == nil {
		gcp.MachineType = stringPointer(defaultGCPMachineType)
	} else if *gcp.MachineType == "" {
		return VMConfig{}, fmt.Errorf("vm config contains empty gcp.machine_type")
	}
	if gcp.BootDiskSize == nil {
		gcp.BootDiskSize = stringPointer(defaultGCPDiskSize)
	} else if *gcp.BootDiskSize == "" {
		return VMConfig{}, fmt.Errorf("vm config contains empty gcp.boot_disk_size")
	}
	if gcp.ImageFamily == nil {
		gcp.ImageFamily = stringPointer(defaultGCPImageFamily)
	} else if *gcp.ImageFamily == "" {
		return VMConfig{}, fmt.Errorf("vm config contains empty gcp.image_family")
	}
	if gcp.ImageProject == nil {
		gcp.ImageProject = stringPointer(defaultGCPImageProject)
	} else if *gcp.ImageProject == "" {
		return VMConfig{}, fmt.Errorf("vm config contains empty gcp.image_project")
	}
	cfg.GCP = gcp
	return cfg, nil
}

func SetGCPVMConfig(projectPath string, cfg GCPConfig) error {
	return saveVMConfig(projectPath, VMConfig{
		Provider: "gcp",
		GCP:      cfg,
	})
}

func RunGCP(projectPath string, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New("vm gcp requires a subcommand: show or set")
	}

	switch args[0] {
	case "show":
		return runGCPShow(projectPath, args[1:], stdout, stderr)
	case "set":
		return runGCPSet(projectPath, args[1:], stdout, stderr)
	default:
		return fmt.Errorf("unknown vm gcp subcommand %q", args[0])
	}
}

func FormatGCPID(projectID, zone, instanceName string) string {
	return strings.Join([]string{"gcp", projectID, zone, instanceName}, ":")
}

func ParseGCPID(value string) (GCPID, error) {
	parts := strings.Split(value, ":")
	if len(parts) != 4 {
		return GCPID{}, fmt.Errorf("invalid GCP target id %q", value)
	}
	if parts[0] != "gcp" {
		return GCPID{}, fmt.Errorf("unsupported target provider %q", parts[0])
	}
	for index, part := range parts[1:] {
		if part == "" {
			return GCPID{}, fmt.Errorf("invalid GCP target id %q: empty field at index %d", value, index+1)
		}
	}
	return GCPID{
		ProjectID:    parts[1],
		Zone:         parts[2],
		InstanceName: parts[3],
	}, nil
}

var runGcloud = func(debug bool, args ...string) error {
	if debug {
		cmd := exec.Command("gcloud", args...)
		cmd.Env = os.Environ()
		cmd.Stdin = os.Stdin
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		return cmd.Run()
	}

	var stdout strings.Builder
	var stderr strings.Builder

	cmd := exec.Command("gcloud", args...)
	cmd.Env = os.Environ()
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf(
			"command failed: gcloud %s: %w\nstdout:\n%s\nstderr:\n%s",
			strings.Join(args, " "),
			err,
			strings.TrimRight(stdout.String(), "\n"),
			strings.TrimRight(stderr.String(), "\n"),
		)
	}
	return nil
}

var captureGcloud = func(args ...string) (string, error) {
	var stdout strings.Builder
	var stderr strings.Builder

	cmd := exec.Command("gcloud", args...)
	cmd.Env = os.Environ()
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf(
			"command failed: gcloud %s: %w\nstdout:\n%s\nstderr:\n%s",
			strings.Join(args, " "),
			err,
			strings.TrimRight(stdout.String(), "\n"),
			strings.TrimRight(stderr.String(), "\n"),
		)
	}
	return stdout.String(), nil
}

var gcloudExitCode = func(err error) int {
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode()
	}
	return -1
}

func CreateGCPInstance(spec GCPInstanceSpec, instanceName string, debug bool) error {
	labels := fmt.Sprintf("app=isotty,project_hash=%s,backend=vm", spec.ProjectHash)
	metadata := fmt.Sprintf(
		"%s=%s,%s=%s",
		gcpWorkspaceMetadataKey,
		defaultGCPWorkspacePath,
		gcpProjectHashMetadataKey,
		spec.ProjectHash,
	)
	return runGcloud(debug,
		"compute", "instances", "create", instanceName,
		"--quiet",
		"--project", spec.ProjectID,
		"--zone", spec.Zone,
		"--machine-type", spec.MachineType,
		"--boot-disk-size", spec.BootDiskSize,
		"--image-family", spec.ImageFamily,
		"--image-project", spec.ImageProject,
		// The agent must find no Google credential in the VM: without these,
		// gcloud attaches the project's default service account and every
		// client library picks it up through the metadata server.
		"--no-service-account",
		"--no-scopes",
		"--labels", labels,
		"--metadata", metadata,
	)
}

const (
	GCPStatusRunning    = "RUNNING"
	GCPStatusTerminated = "TERMINATED"
)

// GCPInstanceStatus returns the instance's status as GCP reports it, such as
// RUNNING or TERMINATED, and "" when the instance does not exist.
func GCPInstanceStatus(projectID, zone, instanceName string) (string, error) {
	output, err := captureGcloud(
		"compute", "instances", "describe", instanceName,
		"--project", projectID,
		"--zone", zone,
		"--format=value(status)",
	)
	if err == nil {
		return strings.TrimSpace(output), nil
	}
	if gcloudExitCode(err) == 1 && strings.Contains(err.Error(), "was not found") {
		return "", nil
	}
	return "", err
}

// GCPBootDisk returns the name and size in GB of the instance's boot disk.
func GCPBootDisk(conn GCPConnection) (string, int, error) {
	output, err := captureGcloud(
		"compute", "instances", "describe", conn.InstanceName,
		"--project", conn.ProjectID,
		"--zone", conn.Zone,
		"--format=value(disks[0].source.basename(),disks[0].diskSizeGb)",
	)
	if err != nil {
		return "", 0, err
	}
	fields := strings.Fields(output)
	if len(fields) != 2 {
		return "", 0, fmt.Errorf("unexpected boot disk of %s: %q", conn.InstanceName, output)
	}
	size, err := strconv.Atoi(fields[1])
	if err != nil {
		return "", 0, fmt.Errorf("unexpected boot disk size of %s: %q", conn.InstanceName, fields[1])
	}
	return fields[0], size, nil
}

// ResizeGCPDisk makes a disk sizeGB large. GCP grows a disk in use without
// stopping its VM, and never shrinks one.
func ResizeGCPDisk(conn GCPConnection, disk string, sizeGB int, debug bool) error {
	return runGcloud(debug,
		"compute", "disks", "resize", disk,
		"--quiet",
		"--project", conn.ProjectID,
		"--zone", conn.Zone,
		"--size", fmt.Sprintf("%dGB", sizeGB),
	)
}

// DiskSizeGB reads a configured disk size, as gcloud takes it: a number of
// GB, or one with GB or TB.
func DiskSizeGB(size string) (int, error) {
	s := strings.ToUpper(strings.TrimSpace(size))
	unit := 1
	switch {
	case strings.HasSuffix(s, "TB"):
		s, unit = strings.TrimSuffix(s, "TB"), 1024
	case strings.HasSuffix(s, "GB"):
		s = strings.TrimSuffix(s, "GB")
	}
	n, err := strconv.Atoi(s)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("disk size %q is not a number of GB or TB", size)
	}
	return n * unit, nil
}

// GrowRootFilesystemCommand widens the root partition and its file system
// to the disk under them, while they are in use. growpart exits 1 when
// there was nothing to widen.
const GrowRootFilesystemCommand = `set -eu
dev=$(findmnt -no SOURCE /)
part=$(basename "$dev")
disk=$(lsblk -no PKNAME "$dev")
n=$(cat /sys/class/block/"$part"/partition)
sudo growpart /dev/"$disk" "$n" || [ $? -eq 1 ]
sudo resize2fs "$dev"`

func WaitForGCPSSH(conn GCPConnection) error {
	deadline := time.Now().Add(2 * time.Minute)
	var lastErr error
	for time.Now().Before(deadline) {
		_, err := captureGcloud(
			"compute", "ssh", gcpSSHInstanceTarget(conn),
			"--project", conn.ProjectID,
			"--zone", conn.Zone,
			"--command", "true",
		)
		if err == nil {
			return nil
		}
		lastErr = err
		time.Sleep(5 * time.Second)
	}
	return fmt.Errorf("wait for SSH: %w", lastErr)
}

func RunGCPRemoteCommand(conn GCPConnection, command string, debug bool) error {
	return runGcloud(debug,
		"compute", "ssh", gcpSSHInstanceTarget(conn),
		"--project", conn.ProjectID,
		"--zone", conn.Zone,
		"--command", command,
	)
}

// RunGCPRemoteCommandWithInput runs command with input on its stdin, for data
// too large for a command line.
func RunGCPRemoteCommandWithInput(conn GCPConnection, command string, input io.Reader) error {
	args := []string{
		"compute", "ssh", gcpSSHInstanceTarget(conn),
		"--project", conn.ProjectID,
		"--zone", conn.Zone,
		"--command", command,
	}
	var stdout strings.Builder
	var stderr strings.Builder
	cmd := exec.Command("gcloud", args...)
	cmd.Env = os.Environ()
	cmd.Stdin = input
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf(
			"command failed: gcloud %s: %w\nstdout:\n%s\nstderr:\n%s",
			strings.Join(args, " "),
			err,
			strings.TrimRight(stdout.String(), "\n"),
			strings.TrimRight(stderr.String(), "\n"),
		)
	}
	return nil
}

func RunGCPInteractiveSSH(args ...string) error {
	if err := interactive.Run(interactive.Process{
		Program: "ssh",
		Args:    args,
		Env:     os.Environ(),
	}); err != nil {
		return fmt.Errorf("interactive ssh failed: %w", err)
	}
	return nil
}

// CaptureGCPRemoteCommandTo streams the command's stdout to w, for output
// too large to hold as a string.
func CaptureGCPRemoteCommandTo(conn GCPConnection, command string, w io.Writer) error {
	args := []string{
		"compute", "ssh", gcpSSHInstanceTarget(conn),
		"--project", conn.ProjectID,
		"--zone", conn.Zone,
		"--command", command,
	}
	var stderr strings.Builder
	cmd := exec.Command("gcloud", args...)
	cmd.Env = os.Environ()
	cmd.Stdout = w
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("command failed: gcloud %s: %w\nstderr:\n%s", strings.Join(args, " "), err, strings.TrimRight(stderr.String(), "\n"))
	}
	return nil
}

func CaptureGCPRemoteCommand(conn GCPConnection, command string) (string, error) {
	return captureGcloud(
		"compute", "ssh", gcpSSHInstanceTarget(conn),
		"--project", conn.ProjectID,
		"--zone", conn.Zone,
		"--command", command,
	)
}

func GCPCommandExitCode(err error) int {
	return gcloudExitCode(err)
}

func DeleteGCPInstance(conn GCPConnection, debug bool) error {
	return runGcloud(debug,
		"compute", "instances", "delete", conn.InstanceName,
		"--quiet",
		"--project", conn.ProjectID,
		"--zone", conn.Zone,
	)
}

func StopGCPInstance(conn GCPConnection, debug bool) error {
	return runGcloud(debug,
		"compute", "instances", "stop", conn.InstanceName,
		"--quiet",
		"--project", conn.ProjectID,
		"--zone", conn.Zone,
	)
}

func StartGCPInstance(conn GCPConnection, debug bool) error {
	return runGcloud(debug,
		"compute", "instances", "start", conn.InstanceName,
		"--quiet",
		"--project", conn.ProjectID,
		"--zone", conn.Zone,
	)
}

func GetGCPWorkspacePath(conn GCPConnection) (string, error) {
	output, err := captureGCPMetadata(conn, gcpWorkspaceMetadataKey)
	if err != nil {
		return "", err
	}
	workspacePath := strings.TrimSpace(output)
	if workspacePath == "" {
		return "", fmt.Errorf("instance %s does not define %s metadata", conn.InstanceName, gcpWorkspaceMetadataKey)
	}
	return workspacePath, nil
}

func GetGCPProjectHash(conn GCPConnection) (string, error) {
	output, err := captureGCPMetadata(conn, gcpProjectHashMetadataKey)
	if err != nil {
		return "", err
	}
	projectHash := strings.TrimSpace(output)
	if projectHash == "" {
		return "", fmt.Errorf("instance %s does not define %s metadata", conn.InstanceName, gcpProjectHashMetadataKey)
	}
	return projectHash, nil
}

func FetchGCPProjectFile(conn GCPConnection, pathInWorkspace string) ([]byte, error) {
	cleanPath := path.Clean(pathInWorkspace)
	if cleanPath == "." || cleanPath == ".." || strings.HasPrefix(cleanPath, "../") || path.IsAbs(cleanPath) {
		return nil, fmt.Errorf("invalid workspace-relative path %q", pathInWorkspace)
	}
	workspacePath, err := GetGCPWorkspacePath(conn)
	if err != nil {
		return nil, err
	}
	remotePath := path.Join(workspacePath, cleanPath)
	output, err := CaptureGCPRemoteCommand(conn, "cat "+strconv.Quote(remotePath))
	if err != nil {
		if GCPCommandExitCode(err) == 1 && strings.Contains(err.Error(), "No such file or directory") {
			return nil, os.ErrNotExist
		}
		return nil, err
	}
	return []byte(output), nil
}

func captureGCPMetadata(conn GCPConnection, key string) (string, error) {
	return captureGcloud(
		"compute", "instances", "describe", conn.InstanceName,
		"--project", conn.ProjectID,
		"--zone", conn.Zone,
		fmt.Sprintf("--format=get(metadata.items.%s)", key),
	)
}

func RefreshGCPSSHConfig(conn GCPConnection, debug bool) error {
	if err := os.MkdirAll(filepath.Dir(conn.SSHConfigPath), 0o755); err != nil {
		return fmt.Errorf("create ssh config directory: %w", err)
	}
	return runGcloud(debug,
		"compute", "config-ssh",
		"--quiet",
		"--project", conn.ProjectID,
		"--ssh-config-file", conn.SSHConfigPath,
	)
}

func runGCPShow(projectPath string, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("vm gcp show", flag.ContinueOnError)
	fs.SetOutput(stderr)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("vm gcp show does not accept arguments")
	}
	vmConfig, err := Load(projectPath)
	if err != nil {
		return err
	}
	cfg := vmConfig.GCP
	fmt.Fprintf(stdout, "machine_type: %s\n", *cfg.MachineType)
	fmt.Fprintf(stdout, "boot_disk_size: %s\n", *cfg.BootDiskSize)
	fmt.Fprintf(stdout, "image_family: %s\n", *cfg.ImageFamily)
	fmt.Fprintf(stdout, "image_project: %s\n", *cfg.ImageProject)
	return nil
}

func runGCPSet(projectPath string, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("vm gcp set", flag.ContinueOnError)
	fs.SetOutput(stderr)
	machineType := fs.String("machine-type", "", "GCP machine type")
	bootDiskSize := fs.String("boot-disk-size", "", "GCP boot disk size")
	imageFamily := fs.String("image-family", "", "GCP image family")
	imageProject := fs.String("image-project", "", "GCP image project")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("vm gcp set does not accept positional arguments")
	}

	updates := GCPConfig{}
	if flagProvided(args, "--machine-type") {
		updates.MachineType = machineType
	}
	if flagProvided(args, "--boot-disk-size") {
		updates.BootDiskSize = bootDiskSize
	}
	if flagProvided(args, "--image-family") {
		updates.ImageFamily = imageFamily
	}
	if flagProvided(args, "--image-project") {
		updates.ImageProject = imageProject
	}
	if updates.MachineType == nil && updates.BootDiskSize == nil && updates.ImageFamily == nil && updates.ImageProject == nil {
		return errors.New("vm gcp set requires at least one flag")
	}

	vmConfig, err := Load(projectPath)
	if err != nil {
		return err
	}
	current := vmConfig.GCP
	if updates.MachineType != nil {
		current.MachineType = updates.MachineType
	}
	if updates.BootDiskSize != nil {
		current.BootDiskSize = updates.BootDiskSize
	}
	if updates.ImageFamily != nil {
		current.ImageFamily = updates.ImageFamily
	}
	if updates.ImageProject != nil {
		current.ImageProject = updates.ImageProject
	}
	vmConfig.GCP = current
	if err := saveVMConfig(projectPath, vmConfig); err != nil {
		return err
	}
	fmt.Fprintln(stdout, "Updated GCP VM config")
	return nil
}

func flagProvided(args []string, name string) bool {
	for i := 0; i < len(args); i++ {
		if args[i] == name {
			return true
		}
		if len(args[i]) > len(name) && strings.HasPrefix(args[i], name+"=") {
			return true
		}
	}
	return false
}

func stringPointer(value string) *string { return &value }

func gcpSSHInstanceTarget(conn GCPConnection) string {
	if conn.User == "" {
		return conn.InstanceName
	}
	return conn.User + "@" + conn.InstanceName
}

type GCPInstance struct {
	Name   string
	Zone   string
	Status string
	// Parent is the instance a child VM belongs to, empty for a project's own VM.
	Parent string
}

// ListGCPInstances returns the VMs of a GCP project that `up` created, by the
// label it puts on them, whichever zone they are in.
func ListGCPInstances(projectID string) ([]GCPInstance, error) {
	output, err := captureGcloud(
		"compute", "instances", "list",
		"--project", projectID,
		"--filter=labels.app=isotty",
		"--format=value(name,zone.basename(),status,labels.isotty_parent)",
	)
	if err != nil {
		return nil, err
	}
	var instances []GCPInstance
	for _, line := range strings.Split(strings.TrimRight(output, "\n"), "\n") {
		if line == "" {
			continue
		}
		fields := strings.Split(line, "\t")
		if len(fields) != 4 {
			return nil, fmt.Errorf("unexpected instance line from gcloud: %q", line)
		}
		instances = append(instances, GCPInstance{Name: fields[0], Zone: fields[1], Status: fields[2], Parent: fields[3]})
	}
	return instances, nil
}
