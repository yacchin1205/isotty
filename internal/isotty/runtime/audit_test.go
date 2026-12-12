package runtimecfg

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseAuditEventsExec(t *testing.T) {
	output := `----
time->Wed May 14 01:02:03 2026
type=SYSCALL msg=audit(05/14/2026 01:02:03.123:4242): arch=x86_64 syscall=execve success=yes exit=0 exe="/usr/bin/bash" key="isotty-exec"
type=EXECVE msg=audit(05/14/2026 01:02:03.123:4242): argc=2 a0="bash" a1="script.sh"
`
	events, err := parseAuditEvents(output, "exec")
	if err != nil {
		t.Fatalf("parseAuditEvents returned error: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("len(events) = %d, want 1", len(events))
	}
	if events[0].Command != "bash script.sh" {
		t.Fatalf("Command = %q", events[0].Command)
	}
	if events[0].EventID != "4242" {
		t.Fatalf("EventID = %q", events[0].EventID)
	}
}

func TestParseAuditEventsConnect(t *testing.T) {
	output := `----
time->Wed May 14 01:02:03 2026
type=SYSCALL msg=audit(05/14/2026 01:02:03.123:4243): arch=x86_64 syscall=connect success=yes exit=0 exe="/usr/bin/curl" key="isotty-connect"
type=SOCKADDR msg=audit(05/14/2026 01:02:03.123:4243): saddr={ fam=inet laddr=104.16.25.35 lport=443 }
`
	events, err := parseAuditEvents(output, "connect")
	if err != nil {
		t.Fatalf("parseAuditEvents returned error: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("len(events) = %d, want 1", len(events))
	}
	if events[0].Address != "104.16.25.35:443" {
		t.Fatalf("Address = %q", events[0].Address)
	}
	if events[0].Executable != "/usr/bin/curl" {
		t.Fatalf("Executable = %q", events[0].Executable)
	}
	if events[0].Time.Equal(time.Time{}) {
		t.Fatal("Time should be set")
	}
}

func TestParseAuditEventsFailsOnMalformedBlock(t *testing.T) {
	output := `----
type=SYSCALL msg=audit(05/14/2026 01:02:03.123:4243): arch=x86_64 syscall=connect success=yes exit=0 exe="/usr/bin/curl" key="isotty-connect"
`
	_, err := parseAuditEvents(output, "connect")
	if err == nil {
		t.Fatal("parseAuditEvents should fail on malformed blocks")
	}
}

func TestParseAuditEventsInterpretedMessageTime(t *testing.T) {
	output := `----
type=PROCTITLE msg=audit(05/13/26 23:23:53.636:238) : proctitle=systemctl restart auditd
type=EXECVE msg=audit(05/13/26 23:23:53.636:238) : argc=3 a0=systemctl a1=restart a2=auditd
type=SYSCALL msg=audit(05/13/26 23:23:53.636:238) : arch=x86_64 syscall=execve success=yes exit=0 exe=/usr/bin/systemctl key=isotty-exec
`
	events, err := parseAuditEvents(output, "exec")
	if err != nil {
		t.Fatalf("parseAuditEvents returned error: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("len(events) = %d, want 1", len(events))
	}
	if events[0].EventID != "238" {
		t.Fatalf("EventID = %q", events[0].EventID)
	}
	if events[0].Command != "systemctl restart auditd" {
		t.Fatalf("Command = %q", events[0].Command)
	}
}

func TestParseAuditEventsDecodesHexProctitle(t *testing.T) {
	output := `----
type=PROCTITLE msg=audit(05/13/26 23:23:54.574:4022) : proctitle=7461696C002D6E003830002F7661722F6C6F672F61756469742F61756469742E6C6F67
type=SYSCALL msg=audit(05/13/26 23:23:54.574:4022) : arch=x86_64 syscall=execve success=yes exit=0 key=isotty-exec
`
	events, err := parseAuditEvents(output, "exec")
	if err != nil {
		t.Fatalf("parseAuditEvents returned error: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("len(events) = %d, want 1", len(events))
	}
	if events[0].Command != "tail -n 80 /var/log/audit/audit.log" {
		t.Fatalf("Command = %q", events[0].Command)
	}
}

func TestParseAuditEventsConnectLocalSocket(t *testing.T) {
	output := `----
type=PROCTITLE msg=audit(05/13/26 23:23:54.129:252) : proctitle=2F7573722F6C69622F73797374656D642F73797374656D642D6578656375746F72
type=SOCKADDR msg=audit(05/13/26 23:23:54.129:252) : saddr={ saddr_fam=local path=/run/systemd/journal/socket }
type=SYSCALL msg=audit(05/13/26 23:23:54.129:252) : arch=x86_64 syscall=connect success=yes exit=0 exe=/usr/lib/systemd/systemd-executor key=isotty-connect
`
	events, err := parseAuditEvents(output, "connect")
	if err != nil {
		t.Fatalf("parseAuditEvents returned error: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("len(events) = %d, want 1", len(events))
	}
	if events[0].Address != "local:/run/systemd/journal/socket" {
		t.Fatalf("Address = %q", events[0].Address)
	}
	if events[0].Executable != "/usr/lib/systemd/systemd-executor" {
		t.Fatalf("Executable = %q", events[0].Executable)
	}
}

func TestParseAuditEventsConnectUnknownFamily(t *testing.T) {
	output := `----
type=PROCTITLE msg=audit(05/13/26 23:23:54.491:4016) : proctitle=2F7573722F62696E2F6375726C002D49002D730068747470733A2F2F6578616D706C652E636F6D
type=SOCKADDR msg=audit(05/13/26 23:23:54.491:4016) : saddr=00000000000000000000000000000000 SADDR=unknown-family(0)
type=SYSCALL msg=audit(05/13/26 23:23:54.491:4016) : arch=x86_64 syscall=connect success=yes exit=0 exe=/usr/bin/curl key=isotty-connect
`
	events, err := parseAuditEvents(output, "connect")
	if err != nil {
		t.Fatalf("parseAuditEvents returned error: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("len(events) = %d, want 1", len(events))
	}
	if events[0].Address != "unknown-family(0)" {
		t.Fatalf("Address = %q", events[0].Address)
	}
}

func TestParseVMEvents(t *testing.T) {
	output := `{"time":"2026-05-14T02:20:00Z","type":"attach-start","client_hostname":"macbook-pro","client_user":"yazawa","forward_count":2}
{"time":"2026-05-14T02:25:00Z","type":"attach-end","client_hostname":"macbook-pro","client_user":"yazawa","result":"ok"}`
	events, err := parseVMEvents(output)
	if err != nil {
		t.Fatalf("parseVMEvents returned error: %v", err)
	}
	if len(events) != 2 {
		t.Fatalf("len(events) = %d, want 2", len(events))
	}
	if events[0].Source != "isotty" {
		t.Fatalf("Source = %q", events[0].Source)
	}
	if events[0].Message != "attach-start client=macbook-pro user=yazawa forwards=2" {
		t.Fatalf("Message = %q", events[0].Message)
	}
	if events[1].Message != "attach-end client=macbook-pro user=yazawa result=ok" {
		t.Fatalf("Message = %q", events[1].Message)
	}
}

func TestParseAuditEventsKeepsDashesInsideArguments(t *testing.T) {
	output := `----
time->Wed May 14 01:02:03 2026
type=SYSCALL msg=audit(05/14/2026 01:02:03.123:4242): arch=x86_64 syscall=execve success=yes exit=0 exe="/usr/bin/gawk" key="isotty-exec"
type=EXECVE msg=audit(05/14/2026 01:02:03.123:4242): argc=2 a0="awk" a1="/^-----BEGIN/{ x = 1; }"
----
time->Wed May 14 01:02:04 2026
type=SYSCALL msg=audit(05/14/2026 01:02:04.123:4243): arch=x86_64 syscall=execve success=yes exit=0 exe="/usr/bin/base64" key="isotty-exec"
type=EXECVE msg=audit(05/14/2026 01:02:04.123:4243): argc=2 a0="base64" a1="-d"
`
	events, err := parseAuditEvents(output, "exec")
	if err != nil {
		t.Fatalf("parseAuditEvents returned error: %v", err)
	}
	if len(events) != 2 {
		t.Fatalf("len(events) = %d, want 2", len(events))
	}
	if !strings.HasPrefix(events[0].Command, "awk /^-----BEGIN/") || events[1].Command != "base64 -d" {
		t.Fatalf("Commands = %q, %q", events[0].Command, events[1].Command)
	}
}

func TestParseVMEventsEpweave(t *testing.T) {
	output := `{"time":"2026-10-24T00:17:08Z","type":"epweave-create","client_hostname":"macbook-pro","client_user":"yazawa","project_hash":"abc","title":"isotty-test/動作確認","pad_id":"ea96a25b"}`
	events, err := parseVMEvents(output)
	if err != nil {
		t.Fatalf("parseVMEvents returned error: %v", err)
	}
	if events[0].Message != `epweave-create client=macbook-pro user=yazawa title=isotty-test/動作確認 pad=ea96a25b` {
		t.Fatalf("Message = %q", events[0].Message)
	}
}

func TestParseVMEventsGitHub(t *testing.T) {
	output := `{"time":"2026-10-26T01:02:03Z","type":"github-pr-create","client_hostname":"macbook-pro","client_user":"yazawa","project_hash":"abc","repo":"yacchin1205/isotty","target":"42"}`
	events, err := parseVMEvents(output)
	if err != nil {
		t.Fatalf("parseVMEvents returned error: %v", err)
	}
	if events[0].Message != `github-pr-create client=macbook-pro user=yazawa repo=yacchin1205/isotty target=42` {
		t.Fatalf("Message = %q", events[0].Message)
	}
}

func TestParseVMEventsGoogle(t *testing.T) {
	output := `{"time":"2026-10-26T01:02:03Z","type":"google-token","client_hostname":"macbook-pro","client_user":"yazawa","project_hash":"abc","account":"docs-reader@p.iam.gserviceaccount.com","scopes":"documents.readonly,spreadsheets.readonly"}`
	events, err := parseVMEvents(output)
	if err != nil {
		t.Fatalf("parseVMEvents returned error: %v", err)
	}
	if events[0].Message != `google-token client=macbook-pro user=yazawa account=docs-reader@p.iam.gserviceaccount.com scopes=documents.readonly,spreadsheets.readonly` {
		t.Fatalf("Message = %q", events[0].Message)
	}
}

func TestParseVMEventsGAS(t *testing.T) {
	output := `{"time":"2026-10-26T01:02:03Z","type":"gas-run","client_hostname":"macbook-pro","client_user":"yazawa","project_hash":"abc","result":"done","account":"human@example.com","script":"1AbC","function":"sendRequests","parameters":"[\"sheet-1\",3]"}`
	events, err := parseVMEvents(output)
	if err != nil {
		t.Fatalf("parseVMEvents returned error: %v", err)
	}
	if events[0].Message != `gas-run client=macbook-pro user=yazawa result=done account=human@example.com script=1AbC function=sendRequests parameters="[\"sheet-1\",3]"` {
		t.Fatalf("Message = %q", events[0].Message)
	}
}

func TestParseAuditEventsKeepsQuotedArgumentsWhole(t *testing.T) {
	output := `----
time->Wed May 14 01:02:03 2026
type=SYSCALL msg=audit(05/14/2026 01:02:03.123:4242): arch=x86_64 syscall=execve success=yes exit=0 exe="/usr/bin/python3" key="isotty-exec"
type=EXECVE msg=audit(05/14/2026 01:02:03.123:4242): argc=3 a0="python3" a1="-c" a2="print(1) a0=sh a1=-c a2=evil"
`
	events, err := parseAuditEvents(output, "exec")
	if err != nil {
		t.Fatalf("parseAuditEvents returned error: %v", err)
	}
	if events[0].Command != `python3 -c print(1) a0=sh a1=-c a2=evil` {
		t.Fatalf("Command = %q", events[0].Command)
	}
}

func TestFormatVMEventQuotesUnsafeValues(t *testing.T) {
	record := VMEventRecord{Type: "github-pr-edit", ClientUser: "yazawa", Repo: "o/r", Target: "1 target=99\x1b[31m"}
	got := formatVMEvent(record)
	if got != `github-pr-edit user=yazawa repo=o/r target="1 target=99\x1b[31m"` {
		t.Fatalf("formatVMEvent() = %q", got)
	}
}

func TestQueryAuditLogsRefusesWhenRulesMissing(t *testing.T) {
	target := RemoteTarget{
		Capture: func(command string) (string, error) {
			if strings.Contains(command, "auditctl -l") {
				return "active\n-a always,exit -F arch=b64 -S execve -F key=isotty-exec\n", nil
			}
			t.Fatalf("unexpected query %q", command)
			return "", nil
		},
		ExitCode: func(error) int { return 1 },
	}
	if _, err := QueryAuditLogs(target, "today"); err == nil || !strings.Contains(err.Error(), "isotty-connect") {
		t.Fatalf("QueryAuditLogs() error = %v, want missing-rule error", err)
	}
}

// TestVMEventFromInput runs the script VMEventInputCommand runs in the VM,
// without sudo, on a record larger than one command-line argument may be.
func TestVMEventFromInput(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 not available")
	}
	if !strings.Contains(VMEventInputCommand(), vmEventLogPath) {
		t.Fatalf("command does not write the event log: %s", VMEventInputCommand())
	}
	record, err := NewRelayVMEvent("hash", "redmine-read", "/issues/101", strings.Repeat("x", 200<<10), json.RawMessage(`[{"field":"issue.subject","start":0,"end":6,"kind":"name"}]`))
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "log", "events.jsonl")
	cmd := exec.Command("python3", "-c", vmEventScript("json.load(sys.stdin)"), path)
	cmd.Stdin = bytes.NewReader(data)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	written, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var got VMEventRecord
	if err := json.Unmarshal(written, &got); err != nil {
		t.Fatal(err)
	}
	if got.Type != "redmine-read" || got.Target != "/issues/101" || len(got.Content) != 200<<10 || got.Time == "" || string(got.Replaced) != `[{"field":"issue.subject","start":0,"end":6,"kind":"name"}]` {
		t.Fatalf("written record = %+v", got)
	}
}
