package runtimecfg

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/user"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/yazawa/isotty/internal/isotty/host/gateway"
)

var (
	auditEventIDPattern  = regexp.MustCompile(`audit\(.*:([0-9]+)\)`)
	auditTimePattern     = regexp.MustCompile(`audit\(([0-9]+(?:\.[0-9]+)?):[0-9]+\)`)
	auditDateTimePattern = regexp.MustCompile(`audit\(([0-9]{2}/[0-9]{2}/[0-9]{2} [0-9]{2}:[0-9]{2}:[0-9]{2}(?:\.[0-9]+)?):[0-9]+\)`)
	// ausearch separates records with a line of exactly "----"; command
	// arguments may contain the same dashes (e.g. "-----BEGIN PGP"), so only
	// whole lines count.
	auditBlockSeparator = regexp.MustCompile(`(?m)^----[ \t]*$`)
)

const (
	auditExecKey    = "isotty-exec"
	auditConnectKey = "isotty-connect"
	vmEventLogPath  = gateway.VMEventLogPath
)

var auditPackages = []string{"auditd"}

type AuditEvent struct {
	EventID    string
	Source     string
	Kind       string
	Time       time.Time
	Executable string
	Command    string
	Address    string
	Proctitle  string
	Message    string
}

func (e AuditEvent) RawSummary() string {
	if e.Message != "" {
		return e.Message
	}
	parts := []string{e.Kind}
	if e.Command != "" {
		parts = append(parts, e.Command)
	}
	if e.Address != "" {
		parts = append(parts, e.Address)
	}
	if e.Executable != "" && e.Command == "" {
		parts = append(parts, e.Executable)
	}
	if e.Proctitle != "" && e.Command == "" && e.Executable == "" {
		parts = append(parts, e.Proctitle)
	}
	return strings.Join(parts, " ")
}

type VMEventRecord struct {
	Time           string `json:"time"`
	Type           string `json:"type"`
	ClientHostname string `json:"client_hostname,omitempty"`
	ClientUser     string `json:"client_user,omitempty"`
	ProjectHash    string `json:"project_hash,omitempty"`
	ForwardCount   int    `json:"forward_count,omitempty"`
	Result         string `json:"result,omitempty"`
	Title          string `json:"title,omitempty"`
	PadID          string `json:"pad_id,omitempty"`
	URL            string `json:"url,omitempty"`
	Repo           string `json:"repo,omitempty"`
	Target         string `json:"target,omitempty"`
	Account        string `json:"account,omitempty"`
	Scopes         string `json:"scopes,omitempty"`
	Script         string `json:"script,omitempty"`
	Function       string `json:"function,omitempty"`
	Parameters     string `json:"parameters,omitempty"`
	Zone           string `json:"zone,omitempty"`
	Name           string `json:"name,omitempty"`
	RecordType     string `json:"record_type,omitempty"`
	Before         string `json:"before,omitempty"`
	After          string `json:"after,omitempty"`
	Instance       string `json:"instance,omitempty"`
	Shape          string `json:"shape,omitempty"`
	Expose         string `json:"expose,omitempty"`
	ExternalIP     string `json:"external_ip,omitempty"`
	Sent           int64  `json:"sent,omitempty"`
	Received       int64  `json:"received,omitempty"`
	Seconds        int    `json:"seconds,omitempty"`
	Expires        string `json:"expires,omitempty"`
	Scheme         string `json:"scheme,omitempty"`
	Destination    string `json:"destination,omitempty"`
	Settings       string `json:"settings,omitempty"`
	Archive        string `json:"archive,omitempty"`
	Bundles        string `json:"bundles,omitempty"`
	Digest         string `json:"digest,omitempty"`
	// Content and Replaced are what a Redmine read handed the VM and where
	// the filter replaced something in it.
	Content  string          `json:"content,omitempty"`
	Replaced json.RawMessage `json:"replaced,omitempty"`
	// Reviewed is set on a relay read the human approved before the VM
	// received it.
	Reviewed bool `json:"reviewed,omitempty"`
	// ApprovedBefore is set on a relay read that passed as the human had
	// approved every line of it in earlier reads.
	ApprovedBefore bool `json:"approved_before,omitempty"`
	// Reviewer is set on a relay read a reviewer on the host scored, with
	// the score. Without Reviewed, the score let the read pass in the
	// human's place.
	Reviewer      string  `json:"reviewer,omitempty"`
	ReviewerScore float64 `json:"reviewer_score,omitempty"`
}

type RemoteTarget struct {
	Run     func(command string, debug bool) error
	Capture func(command string) (string, error)
	// CaptureTo streams the command's stdout to w, for output too large to
	// hold as a string.
	CaptureTo func(command string, w io.Writer) error
	ExitCode  func(err error) int
}

func ConfigureAudit(target RemoteTarget, debug bool) error {
	command := strings.Join([]string{
		"set -euo pipefail",
		"export DEBIAN_FRONTEND=noninteractive",
		"sudo apt-get update",
		fmt.Sprintf("sudo apt-get install -y %s", shellJoin(auditPackages)),
		"sudo systemctl enable auditd",
		fmt.Sprintf("sudo sh -c 'cat > /etc/audit/rules.d/isotty.rules <<\"EOF\"\n%s\nEOF'", auditRules()),
		"sudo augenrules --load",
		"sudo systemctl restart auditd",
	}, " && ")
	return target.Run(command, debug)
}

func QueryAuditLogs(target RemoteTarget, start string) ([]AuditEvent, error) {
	if err := checkAuditActive(target); err != nil {
		return nil, err
	}
	execOutput, err := queryAuditKey(target, auditExecKey, start)
	if err != nil {
		return nil, err
	}
	connectOutput, err := queryAuditKey(target, auditConnectKey, start)
	if err != nil {
		return nil, err
	}

	execEvents, err := parseAuditEvents(execOutput, "exec")
	if err != nil {
		return nil, fmt.Errorf("parse exec audit events: %w", err)
	}
	connectEvents, err := parseAuditEvents(connectOutput, "connect")
	if err != nil {
		return nil, fmt.Errorf("parse connect audit events: %w", err)
	}

	vmEvents, err := queryVMEvents(target)
	if err != nil {
		return nil, fmt.Errorf("query isotty VM events: %w", err)
	}

	events := append(execEvents, connectEvents...)
	events = append(events, vmEvents...)
	sortAuditEvents(events)
	return events, nil
}

func sortAuditEvents(events []AuditEvent) {
	sort.Slice(events, func(i, j int) bool {
		if events[i].Time.Equal(events[j].Time) {
			return events[i].EventID < events[j].EventID
		}
		return events[i].Time.Before(events[j].Time)
	})
}

func NewAttachVMEvent(projectHash, eventType string, forwardCount int, result string) (VMEventRecord, error) {
	record, err := newVMEvent(projectHash, eventType)
	if err != nil {
		return VMEventRecord{}, err
	}
	record.ForwardCount = forwardCount
	record.Result = result
	return record, nil
}

// NewDiskVMEvent records a boot disk up grew to its configured size.
func NewDiskVMEvent(projectHash string, fromGB, toGB int) (VMEventRecord, error) {
	record, err := newVMEvent(projectHash, "disk-resize")
	if err != nil {
		return VMEventRecord{}, err
	}
	record.Result = fmt.Sprintf("grown from %dGB to %dGB", fromGB, toGB)
	return record, nil
}

// NewEpweaveVMEvent records a pad write made from the VM through the ep_weave gateway.
func NewEpweaveVMEvent(projectHash, operation, title, padID string) (VMEventRecord, error) {
	record, err := newVMEvent(projectHash, "epweave-"+operation)
	if err != nil {
		return VMEventRecord{}, err
	}
	record.Title = title
	record.PadID = padID
	return record, nil
}

// NewForgeVMEvent records a write the VM made on GitHub, GitLab or
// Bitbucket through the relay; forge is "github", "gitlab" or "bitbucket",
// target the pull or merge request, issue, run, pipeline or job it
// touched, empty for a push.
func NewForgeVMEvent(projectHash, forge, operation, repo, target string) (VMEventRecord, error) {
	record, err := newVMEvent(projectHash, forge+"-"+operation)
	if err != nil {
		return VMEventRecord{}, err
	}
	record.Repo = repo
	record.Target = target
	return record, nil
}

// NewRelayVMEvent records what passed between a filtering relay and the
// VM: for a read ("redmine-read", "gmail-read") what the relay handed the
// VM, after the filter, and where the filter replaced something in it; for
// a write ("gmail-draft") what the VM sent.
func NewRelayVMEvent(projectHash, eventType, target, content string, replaced json.RawMessage) (VMEventRecord, error) {
	record, err := newVMEvent(projectHash, eventType)
	if err != nil {
		return VMEventRecord{}, err
	}
	record.Target = target
	record.Content = content
	record.Replaced = replaced
	return record, nil
}

// NewGoogleVMEvent records an access token the gateway minted for the VM.
func NewGoogleVMEvent(projectHash, serviceAccount string, scopes []string) (VMEventRecord, error) {
	record, err := newVMEvent(projectHash, "google-token")
	if err != nil {
		return VMEventRecord{}, err
	}
	record.Account = serviceAccount
	record.Scopes = strings.Join(scopes, ",")
	return record, nil
}

// NewAWSVMEvent records credentials the gateway obtained for the VM by
// assuming the role, under the session name CloudTrail shows.
func NewAWSVMEvent(projectHash, roleARN, session string, expires time.Time) (VMEventRecord, error) {
	record, err := newVMEvent(projectHash, "aws-credentials")
	if err != nil {
		return VMEventRecord{}, err
	}
	record.Target = roleARN
	record.Name = session
	record.Expires = expires.UTC().Format(time.RFC3339)
	return record, nil
}

// NewWakeVMEvent records a wake an agent asked the host for (wake-request)
// or one the host delivered (wake), with the conversation, when, and the
// prompt it resumes with.
func NewWakeVMEvent(projectHash, eventType, agent, session string, at time.Time, prompt, result string) (VMEventRecord, error) {
	record, err := newVMEvent(projectHash, eventType)
	if err != nil {
		return VMEventRecord{}, err
	}
	record.Target = agent
	record.Name = session
	record.Expires = at.UTC().Format(time.RFC3339)
	record.Parameters = prompt
	record.Result = result
	return record, nil
}

// NewGASVMEvent records an Apps Script function the relay ran for the VM as
// the account, with its arguments and how the run ended.
func NewGASVMEvent(projectHash, account, script, function, parameters, result string) (VMEventRecord, error) {
	record, err := newVMEvent(projectHash, "gas-run")
	if err != nil {
		return VMEventRecord{}, err
	}
	record.Account = account
	record.Script = script
	record.Function = function
	record.Parameters = parameters
	record.Result = result
	return record, nil
}

// NewDNSVMEvent records a DNS record the relay changed for the VM, with the
// record's values before and after, or the change it refused.
func NewDNSVMEvent(projectHash, operation, zone, name, recordType, before, after, result string) (VMEventRecord, error) {
	record, err := newVMEvent(projectHash, "dns-"+operation)
	if err != nil {
		return VMEventRecord{}, err
	}
	record.Zone = zone
	record.Name = name
	record.RecordType = recordType
	record.Before = before
	record.After = after
	record.Result = result
	return record, nil
}

// NewChildVMEvent records a child VM the relay created, started, stopped or
// deleted for the VM, with its shape (machine type, disk, image), the ports
// it opens and its external IP, or the request it refused.
func NewChildVMEvent(projectHash, operation, name, instance, shape, expose, externalIP, result string) (VMEventRecord, error) {
	record, err := newVMEvent(projectHash, "child-"+operation)
	if err != nil {
		return VMEventRecord{}, err
	}
	record.Name = name
	record.Instance = instance
	record.Shape = shape
	record.Expose = expose
	record.ExternalIP = externalIP
	record.Result = result
	return record, nil
}

// NewDokVMEvent records a task the relay ran on DOK for the VM, deleted or
// cancelled, with its shape (plan, image, time limit) and DOK's id of it,
// or the request it refused.
func NewDokVMEvent(projectHash, operation, name, task, shape, result string) (VMEventRecord, error) {
	record, err := newVMEvent(projectHash, "dok-"+operation)
	if err != nil {
		return VMEventRecord{}, err
	}
	record.Name = name
	record.Instance = task
	record.Shape = shape
	record.Result = result
	return record, nil
}

// NewXcodeVMEvent records an operation of the Xcode relay that reaches
// past the host's build output: an install on a device, an archive, its
// validation or its upload, with the project as the VM names it and, for
// an archive, the bundles it holds as id version (build).
func NewXcodeVMEvent(projectHash, operation, project, scheme, destination, settings, archive, bundles, result string) (VMEventRecord, error) {
	record, err := newVMEvent(projectHash, "xcode-"+operation)
	if err != nil {
		return VMEventRecord{}, err
	}
	record.Target = project
	record.Scheme = scheme
	record.Destination = destination
	record.Settings = settings
	record.Archive = archive
	record.Bundles = bundles
	record.Result = result
	return record, nil
}

// NewBrowserVMEvent records what happened in the Chrome window the agent
// drives on the host: kind is open, navigate, input, capture, refused or
// close. where is the page, content what was done or why it was refused;
// by is "agent" for a move that followed the agent's act, and empty for
// one that did not, the human's or the page's own; size and digest are of a picture or a recording handed to the VM.
func NewBrowserVMEvent(projectHash, kind, where, content, by string, size int, digest string) (VMEventRecord, error) {
	record, err := newVMEvent(projectHash, "browser-"+kind)
	if err != nil {
		return VMEventRecord{}, err
	}
	record.Target = where
	record.Content = content
	record.Result = by
	record.Received = int64(size)
	record.Digest = digest
	return record, nil
}

// NewSSHVMEvent records a connection the relay made to a machine on the
// host's network for the VM ("open"), or how it ended ("close"), with the
// bytes each way and how long it lasted.
func NewSSHVMEvent(projectHash, operation, name, address string, sent, received int64, seconds int, result string) (VMEventRecord, error) {
	record, err := newVMEvent(projectHash, "ssh-"+operation)
	if err != nil {
		return VMEventRecord{}, err
	}
	record.Name = name
	record.Target = address
	record.Sent = sent
	record.Received = received
	record.Seconds = seconds
	record.Result = result
	return record, nil
}

// NewForwardVMEvent records a forward the agent asked for and the human
// decided: approved with the port on the host, or declined.
func NewForwardVMEvent(projectHash, name string, remotePort, localPort int, reason, result string) (VMEventRecord, error) {
	record, err := newVMEvent(projectHash, "forward-request")
	if err != nil {
		return VMEventRecord{}, err
	}
	record.Name = name
	record.Target = fmt.Sprintf("VM port %d", remotePort)
	if localPort != 0 {
		record.After = fmt.Sprintf("host port %d", localPort)
	}
	record.Content = reason
	record.Result = result
	return record, nil
}

// NewExtcommandVMEvent records a run of a command the human registered
// on the host: its start, with the arguments and the directory the VM gave,
// and its end, with how long it took and how it ended.
func NewExtcommandVMEvent(projectHash, operation, name string, args []string, dir string, seconds int, result string) (VMEventRecord, error) {
	record, err := newVMEvent(projectHash, "extcommand-"+operation)
	if err != nil {
		return VMEventRecord{}, err
	}
	encoded, err := json.Marshal(args)
	if err != nil {
		return VMEventRecord{}, err
	}
	record.Name = name
	record.Parameters = string(encoded)
	record.Target = dir
	record.Seconds = seconds
	record.Result = result
	return record, nil
}

// NewDockerVMEvent records an image the host's Docker pushed for the VM,
// with the tag it went under and the digest the registry has it as.
func NewDockerVMEvent(projectHash, repo, tag, digest string) (VMEventRecord, error) {
	record, err := newVMEvent(projectHash, "docker-push")
	if err != nil {
		return VMEventRecord{}, err
	}
	record.Repo = repo
	record.Target = tag + "@" + digest
	return record, nil
}

// NewOpenVMEvent records a URL the VM asked the host to open in its browser.
func NewOpenVMEvent(projectHash, url string) (VMEventRecord, error) {
	record, err := newVMEvent(projectHash, "open-url")
	if err != nil {
		return VMEventRecord{}, err
	}
	record.URL = url
	return record, nil
}

func newVMEvent(projectHash, eventType string) (VMEventRecord, error) {
	hostname, err := os.Hostname()
	if err != nil {
		return VMEventRecord{}, fmt.Errorf("resolve client hostname: %w", err)
	}
	currentUser, err := user.Current()
	if err != nil {
		return VMEventRecord{}, fmt.Errorf("resolve client user: %w", err)
	}
	return VMEventRecord{
		Type:           eventType,
		ClientHostname: hostname,
		ClientUser:     currentUser.Username,
		ProjectHash:    projectHash,
	}, nil
}

func RecordVMEvent(target RemoteTarget, record VMEventRecord, debug bool) error {
	command, err := VMEventCommand(record)
	if err != nil {
		return err
	}
	return target.Run(command, debug)
}

// VMEventCommand is what RecordVMEvent runs in the VM, for a caller that
// has more to do there in the same round trip.
func VMEventCommand(record VMEventRecord) (string, error) {
	data, err := json.Marshal(record)
	if err != nil {
		return "", fmt.Errorf("marshal VM event: %w", err)
	}
	return fmt.Sprintf(
		"sudo /usr/bin/python3 -c %s %s %s",
		shellJoin([]string{vmEventScript("json.loads(sys.argv[2])")}),
		shellJoin([]string{vmEventLogPath}),
		shellJoin([]string{string(data)}),
	), nil
}

// VMEventInputCommand records the event its stdin carries as JSON, for an
// event larger than one command-line argument may be.
func VMEventInputCommand() string {
	return fmt.Sprintf("sudo /usr/bin/python3 -c %s %s",
		shellJoin([]string{vmEventScript("json.load(sys.stdin)")}),
		shellJoin([]string{vmEventLogPath}))
}

func vmEventScript(load string) string {
	return `import datetime, json, os, sys; path = sys.argv[1]; entry = ` + load + `; entry["time"] = datetime.datetime.now(datetime.timezone.utc).replace(microsecond=0).isoformat().replace("+00:00", "Z"); os.makedirs(os.path.dirname(path), exist_ok=True); handle = open(path, "a", encoding="utf-8"); handle.write(json.dumps(entry, separators=(",", ":")) + "\n"); handle.close()`
}

func auditRules() string {
	lines := []string{
		fmt.Sprintf("-a always,exit -F arch=b64 -S execve -k %s", auditExecKey),
		fmt.Sprintf("-a always,exit -F arch=b32 -S execve -k %s", auditExecKey),
		fmt.Sprintf("-a always,exit -F arch=b64 -S connect -k %s", auditConnectKey),
		fmt.Sprintf("-a always,exit -F arch=b32 -S connect -k %s", auditConnectKey),
	}
	return strings.Join(lines, "\n")
}

// checkAuditActive distinguishes "nothing happened" from "nothing was
// recorded": with auditd stopped or the rules gone, ausearch would just find
// no matches.
func checkAuditActive(target RemoteTarget) error {
	output, err := target.Capture("systemctl is-active auditd && sudo auditctl -l")
	if err != nil {
		return fmt.Errorf("auditd is not active in the VM, so the log has gaps: %w", err)
	}
	for _, key := range []string{auditExecKey, auditConnectKey} {
		if !strings.Contains(output, "-k "+key) && !strings.Contains(output, "key="+key) {
			return fmt.Errorf("audit rule %q is not loaded in the VM, so the log has gaps; `isotty up` reinstalls the rules", key)
		}
	}
	return nil
}

func queryAuditKey(target RemoteTarget, key, start string) (string, error) {
	output, err := target.Capture(fmt.Sprintf("sudo ausearch --input-logs -i --start %s --key %s", start, key))
	if err == nil {
		return output, nil
	}
	if target.ExitCode(err) == 1 && strings.Contains(err.Error(), "<no matches>") {
		return "", nil
	}
	return "", err
}

func queryVMEvents(target RemoteTarget) ([]AuditEvent, error) {
	output, err := target.Capture(`sudo /usr/bin/python3 -c 'import os,sys; path=sys.argv[1]; 
if os.path.exists(path):
    with open(path, "r", encoding="utf-8") as handle:
        sys.stdout.write(handle.read())' /var/log/isotty/events.jsonl`)
	if err != nil {
		return nil, err
	}
	return parseVMEvents(output)
}

func parseAuditEvents(output, kind string) ([]AuditEvent, error) {
	if strings.TrimSpace(output) == "" {
		return nil, nil
	}

	var events []AuditEvent
	blocks := auditBlockSeparator.Split(output, -1)
	for index, block := range blocks {
		block = strings.TrimSpace(block)
		if block == "" {
			continue
		}
		event, err := parseAuditBlock(block, kind)
		if err != nil {
			return nil, fmt.Errorf("block %d: %w", index+1, err)
		}
		events = append(events, event)
	}
	return events, nil
}

func parseVMEvents(output string) ([]AuditEvent, error) {
	if strings.TrimSpace(output) == "" {
		return nil, nil
	}

	lines := strings.Split(output, "\n")
	events := make([]AuditEvent, 0, len(lines))
	for index, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}

		var record VMEventRecord
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			return nil, fmt.Errorf("line %d: parse VM event JSON: %w", index+1, err)
		}
		if strings.TrimSpace(record.Time) == "" {
			return nil, fmt.Errorf("line %d: missing VM event time", index+1)
		}
		parsedTime, err := time.Parse(time.RFC3339, record.Time)
		if err != nil {
			return nil, fmt.Errorf("line %d: parse VM event time: %w", index+1, err)
		}
		if strings.TrimSpace(record.Type) == "" {
			return nil, fmt.Errorf("line %d: missing VM event type", index+1)
		}

		events = append(events, AuditEvent{
			EventID: fmt.Sprintf("vm-event-%d", index+1),
			Source:  "isotty",
			Kind:    "isotty",
			Time:    parsedTime.UTC(),
			Message: formatVMEvent(record),
		})
	}
	return events, nil
}

func parseAuditBlock(block, kind string) (AuditEvent, error) {
	lines := strings.Split(block, "\n")
	event := AuditEvent{Kind: kind, Source: "auditd"}
	var argv []string

	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if event.EventID == "" {
			if match := auditEventIDPattern.FindStringSubmatch(line); len(match) == 2 {
				event.EventID = match[1]
			}
		}
		if event.Time.IsZero() {
			if parsed, ok := parseAuditDisplayTime(line); ok {
				event.Time = parsed
			}
			if parsed, ok := parseAuditMessageTime(line); ok {
				event.Time = parsed
			}
			if match := auditTimePattern.FindStringSubmatch(line); len(match) == 2 {
				if ts, err := strconv.ParseFloat(match[1], 64); err == nil {
					seconds := int64(ts)
					nanos := int64((ts - float64(seconds)) * float64(time.Second))
					event.Time = time.Unix(seconds, nanos).UTC()
				}
			}
		}
		if strings.Contains(line, ` exe="`) {
			event.Executable = extractQuotedValue(line, "exe")
		}
		if event.Executable == "" && strings.Contains(line, " exe=") {
			event.Executable = extractFieldValue(line, "exe")
		}
		if strings.Contains(line, " proctitle=") || strings.HasPrefix(line, "proctitle=") {
			event.Proctitle = parseProctitle(extractFieldValue(line, "proctitle"))
		}
		if strings.HasPrefix(line, "type=EXECVE ") || strings.Contains(line, " type=EXECVE ") {
			args := extractExecArgs(line)
			if len(args) > 0 {
				argv = args
			}
		}
		if kind == "connect" {
			if address := parseSocketAddress(line); address != "" {
				event.Address = address
			}
		}
	}

	if !event.Time.IsZero() && len(argv) > 0 {
		event.Command = strings.Join(argv, " ")
	}
	if event.Time.IsZero() {
		return AuditEvent{}, fmt.Errorf("missing audit timestamp in block: %q", firstLine(block))
	}
	if event.EventID == "" {
		return AuditEvent{}, fmt.Errorf("missing audit event id in block: %q", firstLine(block))
	}
	if event.Command == "" {
		switch {
		case event.Executable != "":
			event.Command = event.Executable
		case event.Proctitle != "":
			event.Command = event.Proctitle
		case kind == "exec":
			event.Command = "[unparsed exec]"
		}
	}
	if kind == "connect" && event.Address == "" {
		switch {
		case event.Executable != "":
			event.Address = "[unparsed target] exe=" + event.Executable
		case event.Proctitle != "":
			event.Address = "[unparsed target] proctitle=" + event.Proctitle
		default:
			event.Address = "[unparsed target]"
		}
	}
	return event, nil
}

func extractQuotedValue(line, key string) string {
	pattern := key + `="`
	start := strings.Index(line, pattern)
	if start < 0 {
		return ""
	}
	start += len(pattern)
	end := strings.Index(line[start:], `"`)
	if end < 0 {
		return ""
	}
	return line[start : start+end]
}

func extractFieldValue(line, key string) string {
	pattern := key + "="
	start := strings.Index(line, pattern)
	if start < 0 {
		return ""
	}
	start += len(pattern)
	end := strings.IndexAny(line[start:], " }")
	if end < 0 {
		return line[start:]
	}
	return line[start : start+end]
}

func parseAuditDisplayTime(line string) (time.Time, bool) {
	if !strings.HasPrefix(line, "time->") {
		return time.Time{}, false
	}
	value := strings.TrimSpace(strings.TrimPrefix(line, "time->"))
	parsed, err := time.ParseInLocation("Mon Jan 2 15:04:05 2006", value, time.UTC)
	if err != nil {
		return time.Time{}, false
	}
	return parsed.UTC(), true
}

func parseAuditMessageTime(line string) (time.Time, bool) {
	match := auditDateTimePattern.FindStringSubmatch(line)
	if len(match) != 2 {
		return time.Time{}, false
	}
	layouts := []string{
		"01/02/06 15:04:05.000",
		"01/02/06 15:04:05",
	}
	for _, layout := range layouts {
		parsed, err := time.ParseInLocation(layout, match[1], time.UTC)
		if err == nil {
			return parsed.UTC(), true
		}
	}
	return time.Time{}, false
}

func parseSocketAddress(line string) string {
	if strings.Contains(line, "unknown-family(") {
		return extractAfter(line, "SADDR=")
	}

	family := extractFieldValue(line, "saddr_fam")
	if family == "" {
		family = extractFieldValue(line, "fam")
	}
	switch family {
	case "inet", "inet6":
		addr := extractFieldValue(line, "laddr")
		port := extractFieldValue(line, "lport")
		if addr == "" || port == "" {
			return ""
		}
		return addr + ":" + port
	case "local":
		path := extractFieldValue(line, "path")
		if path == "" {
			return "local:[unknown]"
		}
		return "local:" + path
	}

	if strings.Contains(line, "laddr=") {
		addr := extractFieldValue(line, "laddr")
		port := extractFieldValue(line, "lport")
		if addr != "" && port != "" {
			return addr + ":" + port
		}
	}
	return ""
}

func parseProctitle(value string) string {
	if value == "" {
		return ""
	}
	if decoded, ok := decodeHexProctitle(value); ok {
		return decoded
	}
	return value
}

func decodeHexProctitle(value string) (string, bool) {
	if len(value)%2 != 0 {
		return "", false
	}
	for _, r := range value {
		if !strings.ContainsRune("0123456789abcdefABCDEF", r) {
			return "", false
		}
	}
	decoded, err := hex.DecodeString(value)
	if err != nil {
		return "", false
	}
	parts := strings.FieldsFunc(string(decoded), func(r rune) bool {
		return r == 0
	})
	if len(parts) == 0 {
		return "", false
	}
	return strings.Join(parts, " "), true
}

func extractAfter(line, prefix string) string {
	start := strings.Index(line, prefix)
	if start < 0 {
		return ""
	}
	return strings.TrimSpace(line[start+len(prefix):])
}

// formatVMEvent quotes every value the VM chose: the line is printed to the
// human's terminal and the log file is writable in the VM.
func formatVMEvent(record VMEventRecord) string {
	parts := []string{quoteField(record.Type)}
	add := func(name, value string) {
		if value != "" {
			parts = append(parts, name+"="+quoteField(value))
		}
	}
	add("client", record.ClientHostname)
	add("user", record.ClientUser)
	if record.ForwardCount > 0 {
		parts = append(parts, fmt.Sprintf("forwards=%d", record.ForwardCount))
	}
	add("result", record.Result)
	add("title", record.Title)
	add("pad", record.PadID)
	add("url", record.URL)
	add("repo", record.Repo)
	add("target", record.Target)
	add("account", record.Account)
	add("scopes", record.Scopes)
	add("script", record.Script)
	add("function", record.Function)
	add("parameters", record.Parameters)
	add("name", record.Name)
	add("expires", record.Expires)
	return strings.Join(parts, " ")
}

// quoteField leaves plain values readable and escapes the rest, so a value
// cannot carry control sequences or fake another field.
func quoteField(value string) string {
	for _, r := range value {
		if r <= ' ' || r == '"' || r == '\\' || r == 0x7f || !strconv.IsPrint(r) {
			return strconv.Quote(value)
		}
	}
	return value
}

func firstLine(block string) string {
	lines := strings.Split(block, "\n")
	if len(lines) == 0 {
		return ""
	}
	return strings.TrimSpace(lines[0])
}

func extractExecArgs(line string) []string {
	args := make(map[int]string)
	for _, field := range splitAuditFields(line) {
		if !strings.HasPrefix(field, "a") {
			continue
		}
		parts := strings.SplitN(field, "=", 2)
		if len(parts) != 2 || len(parts[0]) < 2 {
			continue
		}
		index, err := strconv.Atoi(parts[0][1:])
		if err != nil {
			continue
		}
		value := strings.Trim(parts[1], `"`)
		args[index] = value
	}
	if len(args) == 0 {
		return nil
	}
	indexes := make([]int, 0, len(args))
	for index := range args {
		indexes = append(indexes, index)
	}
	sort.Ints(indexes)
	result := make([]string, 0, len(indexes))
	for _, index := range indexes {
		result = append(result, args[index])
	}
	return result
}

// splitAuditFields splits an `ausearch -i` line on whitespace outside double
// quotes, so an argument such as a1="x a0=y" stays one field and cannot pose
// as another argument.
func splitAuditFields(line string) []string {
	var fields []string
	var current strings.Builder
	inQuotes := false
	for _, r := range line {
		switch {
		case r == '"':
			inQuotes = !inQuotes
			current.WriteRune(r)
		case !inQuotes && (r == ' ' || r == '\t'):
			if current.Len() > 0 {
				fields = append(fields, current.String())
				current.Reset()
			}
		default:
			current.WriteRune(r)
		}
	}
	if current.Len() > 0 {
		fields = append(fields, current.String())
	}
	return fields
}
