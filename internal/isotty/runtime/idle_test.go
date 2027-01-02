package runtimecfg

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// idleVM is isotty-idle written against a directory of the test's, with a
// systemctl that records being asked to power off.
type idleVM struct {
	t                                        *testing.T
	script, states, config, lastWork, events string
	poweroffs, said                          string
	notice                                   int
	env                                      []string
}

func newIdleVM(t *testing.T, seconds int) *idleVM {
	t.Helper()
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not available")
	}
	dir := t.TempDir()
	vm := &idleVM{t: t, script: filepath.Join(dir, "isotty-idle"), states: filepath.Join(dir, "idle"),
		config: filepath.Join(dir, "idle-stop.json"), lastWork: filepath.Join(dir, "idle-last-work.json"),
		events: filepath.Join(dir, "log", "events.jsonl"), poweroffs: filepath.Join(dir, "poweroffs"), said: filepath.Join(dir, "said")}
	script := strings.NewReplacer(
		"__ISOTTY_IDLE_STATE__", vm.states,
		"__ISOTTY_IDLE_CONFIG__", vm.config,
		"__ISOTTY_IDLE_LAST_WORK__", vm.lastWork,
		"__ISOTTY_IDLE_NOTICE__", filepath.Join(dir, "idle-notice.json"),
		"__ISOTTY_IDLE_UNREAD__", filepath.Join(dir, "idle-opeco-unread.json"),
		"__ISOTTY_NOTES__", filepath.Join(dir, "isotty-notes"),
		"__ISOTTY_IDLE_PADS__", filepath.Join(dir, "idle-pads.json"),
		"__ISOTTY_WAKE__", filepath.Join(dir, "bin", "isotty-wake"),
		"__ISOTTY_EVENTS__", vm.events,
		// Booted long ago: a runner may have booted minutes before the test.
		"__ISOTTY_KERNEL_STAT__", filepath.Join(dir, "stat"),
		"__ISOTTY_OPECO_SESSION__", filepath.Join(dir, "opeco-session"),
		"__ISOTTY_OPECO_DIR__", dir,
	).Replace(idleClient)
	bin := filepath.Join(dir, "bin")
	for path, content := range map[string]string{
		vm.script:                       script,
		filepath.Join(dir, "stat"):      "cpu 0 0 0 0\nbtime 1000000000\n",
		filepath.Join(bin, "systemctl"): "#!/bin/sh\necho \"$@\" >> " + vm.poweroffs + "\n",
		// isotty-wake say <session> <prompt>: types into the session's pane,
		// which there is none of for a session named without-pane.
		filepath.Join(bin, "isotty-wake"): "#!/bin/sh\n[ \"$2\" = without-pane ] && { echo 'runs outside tmux' >&2; exit 1; }\necho \"$2 $(printf %s \"$3\" | base64 -d)\" >> " + vm.said + "\n",
		// tmux list-clients: the terminals attached, one unless the test
		// took it away.
		filepath.Join(bin, "tmux"): "#!/bin/sh\n[ \"$*\" = list-clients ] || exit 2\n[ -f " + filepath.Join(dir, "detached") + " ] || echo '/dev/pts/0: isotty'\n",
		// sudo -u <owner> -H runs the rest as the owner; here, as the test.
		filepath.Join(bin, "sudo"): "#!/bin/sh\nshift 3\nexec \"$@\"\n",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(vm.states, 0o755); err != nil {
		t.Fatal(err)
	}
	// The agents run in tmux, as they do in the session attach opens.
	vm.env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"), "TMUX=/tmp/tmux-1000/default,1,0")
	vm.setSeconds(seconds)
	return vm
}

func (vm *idleVM) setSeconds(seconds int) {
	vm.t.Helper()
	if err := os.WriteFile(vm.config, []byte(fmt.Sprintf("{\"seconds\": %d, \"notice_seconds\": %d}\n", seconds, vm.notice)), 0o644); err != nil {
		vm.t.Fatal(err)
	}
}

// hook runs the hook as an agent may, through a shell: `&& :` keeps the
// shell from replacing itself with python3.
func (vm *idleVM) hook(agent string, event map[string]any) string {
	vm.t.Helper()
	input, err := json.Marshal(event)
	if err != nil {
		vm.t.Fatal(err)
	}
	cmd := exec.Command("sh", "-c", "python3 "+vm.script+" hook "+agent+" && :")
	cmd.Env = vm.env
	cmd.Stdin = strings.NewReader(string(input))
	out, err := cmd.Output()
	if err != nil {
		vm.t.Fatalf("hook %v: %v", event, err)
	}
	return string(out)
}

func (vm *idleVM) check() {
	vm.t.Helper()
	cmd := exec.Command("python3", vm.script, "check")
	cmd.Env = vm.env
	if out, err := cmd.CombinedOutput(); err != nil {
		vm.t.Fatalf("check: %v\n%s", err, out)
	}
}

func (vm *idleVM) poweredOff() bool {
	_, err := os.Stat(vm.poweroffs)
	return err == nil
}

func (vm *idleVM) state(agent, session string) map[string]any {
	vm.t.Helper()
	data, err := os.ReadFile(filepath.Join(vm.states, agent+"-"+session+".json"))
	if err != nil {
		return nil
	}
	var state map[string]any
	if err := json.Unmarshal(data, &state); err != nil {
		vm.t.Fatal(err)
	}
	return state
}

// age moves every time isotty-idle counts back by d, as if that long had
// passed.
func (vm *idleVM) age(d time.Duration) {
	vm.t.Helper()
	info, err := os.Stat(vm.config)
	if err != nil {
		vm.t.Fatal(err)
	}
	past := info.ModTime().Add(-d)
	if err := os.Chtimes(vm.config, past, past); err != nil {
		vm.t.Fatal(err)
	}
	entries, err := os.ReadDir(vm.states)
	if err != nil {
		vm.t.Fatal(err)
	}
	paths := []string{vm.lastWork}
	for _, e := range entries {
		paths = append(paths, filepath.Join(vm.states, e.Name()))
	}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			vm.t.Fatal(err)
		}
		var state map[string]any
		if err := json.Unmarshal(data, &state); err != nil {
			vm.t.Fatal(err)
		}
		state["at"] = state["at"].(float64) - d.Seconds()
		data, _ = json.Marshal(state)
		if err := os.WriteFile(path, data, 0o644); err != nil {
			vm.t.Fatal(err)
		}
	}
}

func event(name, session string, fields map[string]any) map[string]any {
	e := map[string]any{"hook_event_name": name, "session_id": session}
	if name == "Stop" {
		e["stop_hook_active"] = false
	}
	for k, v := range fields {
		e[k] = v
	}
	return e
}

// The VM keeps running while a session works or will be woken, and powers
// off once no session has had work for the configured time, saying why.
func TestIdleStopFollowsTheAgentsWork(t *testing.T) {
	vm := newIdleVM(t, 1800)
	vm.hook("claude", event("UserPromptSubmit", "s1", nil))
	if got := vm.state("claude", "s1"); got["state"] != "working" {
		t.Fatalf("after a prompt: %v", got)
	}
	vm.age(time.Hour)
	vm.check()
	if vm.poweredOff() {
		t.Fatal("powered off while a turn ran")
	}

	// A turn that leaves a scheduled prompt still has work.
	vm.hook("claude", event("Stop", "s1", map[string]any{"background_tasks": []any{}, "session_crons": []any{map[string]any{"schedule": "*/5 * * * *"}}}))
	if got := vm.state("claude", "s1"); got["state"] != "waiting" {
		t.Fatalf("after a turn with a cron: %v", got)
	}
	vm.age(time.Hour)
	vm.check()
	if vm.poweredOff() {
		t.Fatal("powered off while a scheduled prompt waited")
	}

	vm.hook("claude", event("Stop", "s1", map[string]any{"background_tasks": []any{}, "session_crons": []any{}}))
	vm.age(29 * time.Minute)
	vm.check()
	if vm.poweredOff() {
		t.Fatal("powered off before the time without work")
	}
	vm.age(2 * time.Minute)
	vm.check()
	if !vm.poweredOff() {
		t.Fatal("did not power off after the time without work")
	}
	log, err := os.ReadFile(vm.events)
	if err != nil || !strings.Contains(string(log), `"type":"idle-stop"`) || !strings.Contains(string(log), "no agent work for 31 minutes") {
		t.Fatalf("event log: %s %v", log, err)
	}
}

// A turn the human interrupts ends without Stop; the idle prompt or Codex's
// Interrupt ends its work, but not the work of a session that waits for a
// scheduled prompt.
func TestIdleStopSeesAnInterruptedTurnEnd(t *testing.T) {
	vm := newIdleVM(t, 1800)
	vm.hook("claude", event("UserPromptSubmit", "s1", nil))
	vm.hook("claude", event("Notification", "s1", map[string]any{"notification_type": "idle_prompt"}))
	if got := vm.state("claude", "s1"); got["state"] != "idle" {
		t.Fatalf("after the idle prompt: %v", got)
	}
	vm.hook("claude", event("Stop", "s2", map[string]any{"session_crons": []any{map[string]any{"schedule": "0 * * * *"}}}))
	vm.hook("claude", event("Notification", "s2", nil))
	if got := vm.state("claude", "s2"); got["state"] != "waiting" {
		t.Fatalf("the idle prompt ended a wait for a scheduled prompt: %v", got)
	}
	vm.hook("codex", event("UserPromptSubmit", "t1", nil))
	vm.hook("codex", event("Interrupt", "t1", nil))
	if got := vm.state("codex", "t1"); got["state"] != "idle" {
		t.Fatalf("after Codex's interrupt: %v", got)
	}
}

// Codex reads a Stop hook's stdout as JSON; a session that ends leaves no
// state, nor does one whose agent is gone.
func TestIdleStopForgetsSessionsThatEnded(t *testing.T) {
	vm := newIdleVM(t, 1800)
	vm.hook("codex", event("UserPromptSubmit", "t1", nil))
	if out := vm.hook("codex", event("Stop", "t1", nil)); strings.TrimSpace(out) != "{}" {
		t.Fatalf("Stop answered %q", out)
	}
	vm.hook("codex", event("SessionEnd", "t1", nil))
	if got := vm.state("codex", "t1"); got != nil {
		t.Fatalf("an ended session is left: %v", got)
	}

	gone := exec.Command("true")
	if err := gone.Run(); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(map[string]any{"agent": "claude", "session": "dead", "state": "working", "pid": gone.ProcessState.Pid(), "pid_start": "0", "at": float64(time.Now().Unix())})
	if err := os.WriteFile(filepath.Join(vm.states, "claude-dead.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	vm.age(time.Hour)
	vm.check()
	if got := vm.state("claude", "dead"); got != nil {
		t.Fatalf("a session whose agent is gone is left: %v", got)
	}
	if !vm.poweredOff() {
		t.Fatal("a session whose agent is gone kept the VM up")
	}
}

func TestIdleStopZeroNeverStops(t *testing.T) {
	vm := newIdleVM(t, 0)
	vm.age(24 * time.Hour)
	vm.check()
	if vm.poweredOff() {
		t.Fatal("powered off with the stop turned off")
	}
}

// The hooks are the command's own, so another up replaces them and leaves
// the human's alone.
func TestIdleHooks(t *testing.T) {
	for agent, want := range map[string][]string{
		"claude": {"UserPromptSubmit", "Stop", "SessionEnd", `"matcher":"idle_prompt"`, ".claude/settings.json"},
		"codex":  {"UserPromptSubmit", "Stop", "SessionEnd", "Interrupt", ".codex/hooks.json"},
	} {
		file, hooks := idleHooks(agent)
		got := file + string(hooks)
		for _, w := range want {
			if !strings.Contains(got, w) {
				t.Errorf("%s hooks lack %s: %s", agent, w, got)
			}
		}
		if !strings.Contains(string(hooks), `"command":"`+IdleClientPath+" hook "+agent+`"`) {
			t.Errorf("%s hooks: %s", agent, hooks)
		}
	}
	command := IdleStopCommand([]string{"claude"}, 30*time.Minute, 5*time.Minute, "/usr/local/bin/isotty-opeco-session", "/var/lib/isotty/opeco", "/usr/local/bin/isotty-wake", "/usr/local/bin/isotty-notes")
	for _, w := range []string{"enable --now isotty-idle.timer", "hooks \"$HOME\"/.claude/settings.json", "'" + IdleClientPath + " hook claude'"} {
		if !strings.Contains(command, w) {
			t.Errorf("command lacks %s", w)
		}
	}
}

// A VM that keeps an opeco session says on its card why it powers off.
func TestIdleStopTellsTheOpecoSession(t *testing.T) {
	vm := newIdleVM(t, 1800)
	told := filepath.Join(filepath.Dir(vm.script), "told")
	if err := os.WriteFile(filepath.Join(filepath.Dir(vm.script), "opeco-session"), []byte("#!/bin/sh\necho \"$@\" > "+told+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	vm.age(time.Hour)
	vm.check()
	data, err := os.ReadFile(told)
	if err != nil || !strings.HasPrefix(string(data), "notify VM powered off: no agent work for") {
		t.Fatalf("told %q %v", data, err)
	}
	if !vm.poweredOff() {
		t.Fatal("did not power off")
	}
}

// An opeco session that cannot be told holds up nothing: the VM powers off.
func TestIdleStopGoesOnWhenOpecoFails(t *testing.T) {
	vm := newIdleVM(t, 1800)
	if err := os.WriteFile(filepath.Join(filepath.Dir(vm.script), "opeco-session"), []byte("#!/bin/sh\necho offline >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	vm.age(time.Hour)
	vm.check()
	if !vm.poweredOff() {
		t.Fatal("a failing opeco session held the power-off up")
	}
}

func (vm *idleVM) saidTo() string {
	data, err := os.ReadFile(vm.said)
	if err != nil {
		return ""
	}
	return string(data)
}

// Before the power-off each session without work is told of it once, and
// the turn that answers is not work: the VM powers off when it was going to.
func TestIdleStopTellsTheAgentsBeforeIt(t *testing.T) {
	vm := newIdleVM(t, 1800)
	vm.notice = 300
	vm.setSeconds(1800)
	for _, session := range []string{"s1", "without-pane"} {
		vm.hook("claude", event("UserPromptSubmit", session, nil))
		vm.hook("claude", event("Stop", session, nil))
	}
	vm.age(24 * time.Minute)
	vm.check()
	if said := vm.saidTo(); said != "" {
		t.Fatalf("told too early: %s", said)
	}
	vm.age(2 * time.Minute)
	vm.check()
	said := vm.saidTo()
	if !strings.HasPrefix(said, "s1 isotty: this VM powers off in about 4 minutes") || strings.Contains(said, "without-pane") {
		t.Fatalf("said: %q", said)
	}
	if got := vm.state("claude", "s1"); got["state"] != "noticed" {
		t.Fatalf("after the notice: %v", got)
	}
	// A session that could not be told stays as it was.
	if got := vm.state("claude", "without-pane"); got["state"] != "idle" {
		t.Fatalf("a session without a pane: %v", got)
	}
	log, err := os.ReadFile(vm.events)
	if err != nil || !strings.Contains(string(log), `"type":"idle-notice"`) || !strings.Contains(string(log), "told 1 sessions") {
		t.Fatalf("event log: %s %v", log, err)
	}

	// The notice's own turn, with a background task it left, is not work.
	vm.hook("claude", event("UserPromptSubmit", "s1", nil))
	if got := vm.state("claude", "s1"); got["state"] != "farewell" {
		t.Fatalf("the notice's turn: %v", got)
	}
	vm.age(time.Minute)
	vm.check()
	vm.hook("claude", event("Stop", "s1", map[string]any{"background_tasks": []any{map[string]any{"id": "b1"}}, "session_crons": []any{}}))
	if got := vm.state("claude", "s1"); got["state"] != "idle" {
		t.Fatalf("after the notice's turn: %v", got)
	}
	vm.check()
	if vm.poweredOff() || strings.Count(vm.saidTo(), "isotty:") != 1 {
		t.Fatalf("powered off early, or told twice: %q", vm.saidTo())
	}
	vm.age(4 * time.Minute)
	vm.check()
	if !vm.poweredOff() {
		t.Fatal("did not power off when it was going to")
	}
}

// A prompt of the human's after the notice is work again, and the VM stays.
func TestIdleStopIsCalledOffByWorkAfterTheNotice(t *testing.T) {
	vm := newIdleVM(t, 1800)
	vm.notice = 300
	vm.setSeconds(1800)
	vm.hook("claude", event("UserPromptSubmit", "s1", nil))
	vm.hook("claude", event("Stop", "s1", nil))
	vm.age(26 * time.Minute)
	vm.check()
	vm.hook("claude", event("UserPromptSubmit", "s1", nil))
	vm.hook("claude", event("Stop", "s1", nil))
	// The human answers what the agent left.
	vm.hook("claude", event("UserPromptSubmit", "s1", nil))
	if got := vm.state("claude", "s1"); got["state"] != "working" {
		t.Fatalf("the human's prompt: %v", got)
	}
	vm.age(10 * time.Minute)
	vm.check()
	if vm.poweredOff() {
		t.Fatal("powered off while the human's turn ran")
	}
	// The time without work starts anew, and with it the notice.
	vm.hook("claude", event("Stop", "s1", nil))
	vm.age(26 * time.Minute)
	vm.check()
	if vm.poweredOff() || strings.Count(vm.saidTo(), "isotty:") != 2 {
		t.Fatalf("after work again: powered off %v, said %q", vm.poweredOff(), vm.saidTo())
	}
}

// A notice time of 0 tells the agents nothing.
func TestIdleStopWithoutNotice(t *testing.T) {
	vm := newIdleVM(t, 1800)
	vm.hook("claude", event("UserPromptSubmit", "s1", nil))
	vm.hook("claude", event("Stop", "s1", nil))
	vm.age(29 * time.Minute)
	vm.check()
	if vm.saidTo() != "" || vm.poweredOff() {
		t.Fatalf("said %q, powered off %v", vm.saidTo(), vm.poweredOff())
	}
}

// What the human sends through opeco while no agent has work is told to
// the session that last had some, once, and that turn is work: the VM
// stays. A VM that never powers off tells its sessions too.
func TestASessionWithoutWorkIsToldOfOpecoResponses(t *testing.T) {
	vm := newIdleVM(t, 1800)
	dir := filepath.Dir(vm.script)
	pending := filepath.Join(dir, "pending")
	if err := os.WriteFile(filepath.Join(dir, "opeco-session"), []byte("#!/bin/sh\n[ \"$1\" = pending ] && cat "+pending+"\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	unread := func(count, through int) {
		t.Helper()
		if err := os.WriteFile(pending, []byte(fmt.Sprintf("%d unread response(s) through %d in session abc\n", count, through)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, session := range []string{"s1", "s2"} {
		vm.hook("claude", event("UserPromptSubmit", session, nil))
		vm.hook("claude", event("Stop", session, nil))
		vm.age(time.Minute)
	}
	unread(0, 0)
	vm.check()
	if said := vm.saidTo(); said != "" {
		t.Fatalf("told of nothing: %q", said)
	}

	unread(2, 7)
	vm.age(time.Hour)
	vm.check()
	if vm.poweredOff() {
		t.Fatal("powered off as it told a session of the human's word")
	}
	vm.hook("claude", event("UserPromptSubmit", "s2", nil))
	if got := vm.state("claude", "s2"); got["state"] != "working" {
		t.Fatalf("the turn that reads the word: %v", got)
	}
	// A turn that left the word unread is not told of it again.
	vm.hook("claude", event("Stop", "s2", nil))
	vm.check()
	said := vm.saidTo()
	if strings.Count(said, "\n") != 1 || !strings.HasPrefix(said, "s2 isotty: the human sent word through opeco while no agent had work (2 unread).") {
		t.Fatalf("said %q", said)
	}

	vm.setSeconds(0)
	unread(1, 8)
	vm.check()
	if said := vm.saidTo(); strings.Count(said, "\n") != 2 || !strings.Contains(said, "(1 unread)") {
		t.Fatalf("said %q", said)
	}
	log, err := os.ReadFile(vm.events)
	if err != nil || strings.Count(string(log), `"type":"opeco-unread"`) != 2 {
		t.Fatalf("event log: %s %v", log, err)
	}
}

// The pads others wrote on while no agent had work are told to the session
// that last had some, with what reads each, once, and that turn is work.
// The state the host answered is what it is asked with next; while the
// host does not answer, no session is told and the power-off goes on.
func TestASessionWithoutWorkIsToldOfPadsOthersWroteOn(t *testing.T) {
	vm := newIdleVM(t, 1800)
	dir := filepath.Dir(vm.script)
	answer, asked := filepath.Join(dir, "answer"), filepath.Join(dir, "asked")
	if err := os.WriteFile(filepath.Join(dir, "isotty-notes"), []byte("#!/bin/sh\n[ \"$1\" = news ] || exit 2\ncat >> "+asked+"\necho >> "+asked+"\n[ -f "+answer+" ] || { echo 'the host is not reachable' >&2; exit 1; }\ncat "+answer+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	answers := func(content string) {
		t.Helper()
		if err := os.WriteFile(answer, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, session := range []string{"s1", "s2"} {
		vm.hook("claude", event("UserPromptSubmit", session, nil))
		vm.hook("claude", event("Stop", session, nil))
		vm.age(time.Minute)
	}
	answers(`{"state": {"through": "t1", "revs": {"p": 4}}, "news": []}`)
	vm.check()
	if said := vm.saidTo(); said != "" {
		t.Fatalf("told of nothing: %q", said)
	}

	answers(`{"state": {"through": "t2", "revs": {"p": 9}}, "news": [{"pad_id": "p", "title": "isotty/the human's board", "since": 4, "revisions": 9}]}`)
	vm.age(time.Hour)
	vm.check()
	if vm.poweredOff() {
		t.Fatal("powered off as it told a session of the pads")
	}
	want := `s2 isotty: others wrote on the pads of this project while no agent had work. Read what they added and act on what is for you: isotty-notes changes 'isotty/the human'"'"'s board' --since 4` + "\n"
	if said := vm.saidTo(); said != want {
		t.Fatalf("said %q", said)
	}

	if err := os.Remove(answer); err != nil {
		t.Fatal(err)
	}
	vm.check()
	if said := vm.saidTo(); said != want {
		t.Fatalf("said %q", said)
	}
	if !vm.poweredOff() {
		t.Fatal("a host that did not answer held the power-off up")
	}
	got, err := os.ReadFile(asked)
	if err != nil || string(got) != "null\n"+`{"through": "t1", "revs": {"p": 4}}`+"\n"+`{"through": "t2", "revs": {"p": 9}}`+"\n" {
		t.Fatalf("asked with %q %v", got, err)
	}
}

// A turn that ends while no terminal is attached goes on once, told that
// the human does not see it and that opeco reaches them; the turn after
// that ends. With a terminal attached, without an opeco session, or for
// an agent that runs outside tmux, the turn ends as it did.
func TestATurnThatEndsWithoutATerminalIsToldOnce(t *testing.T) {
	for _, agent := range []string{"claude", "codex"} {
		vm := newIdleVM(t, 1800)
		dir := filepath.Dir(vm.script)
		detached := filepath.Join(dir, "detached")
		vm.hook(agent, event("UserPromptSubmit", "s1", nil))
		if err := os.WriteFile(detached, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		if out := vm.hook(agent, event("Stop", "s1", nil)); out != "{}\n" {
			t.Fatalf("%s without an opeco session: %q", agent, out)
		}

		if err := os.WriteFile(filepath.Join(dir, "opeco-session"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		vm.hook(agent, event("UserPromptSubmit", "s1", nil))
		var told struct{ Decision, Reason string }
		out := vm.hook(agent, event("Stop", "s1", nil))
		if err := json.Unmarshal([]byte(out), &told); err != nil || told.Decision != "block" || !strings.Contains(told.Reason, "no terminal is attached") || !strings.Contains(told.Reason, "through opeco") {
			t.Fatalf("%s: %q %v", agent, out, err)
		}
		if got := vm.state(agent, "s1"); got["state"] != "working" {
			t.Fatalf("%s, the turn that goes on: %v", agent, got)
		}
		if out := vm.hook(agent, event("Stop", "s1", map[string]any{"stop_hook_active": true})); out != "{}\n" {
			t.Fatalf("%s, told a second time: %q", agent, out)
		}
		if got := vm.state(agent, "s1"); got["state"] != "idle" {
			t.Fatalf("%s, after the turn that went on: %v", agent, got)
		}

		inTmux := vm.env
		vm.env = append(slices.Clone(inTmux), "TMUX=")
		vm.hook(agent, event("UserPromptSubmit", "s1", nil))
		if out := vm.hook(agent, event("Stop", "s1", nil)); out != "{}\n" {
			t.Fatalf("%s outside tmux: %q", agent, out)
		}
		vm.env = inTmux

		if err := os.Remove(detached); err != nil {
			t.Fatal(err)
		}
		vm.hook(agent, event("UserPromptSubmit", "s1", nil))
		if out := vm.hook(agent, event("Stop", "s1", nil)); out != "{}\n" {
			t.Fatalf("%s with a terminal attached: %q", agent, out)
		}
	}
}

// An agent about to wait on the terminal while none is attached: an
// approval is told to the human through opeco and left for them to give,
// and a question in a dialog is refused with word to ask through opeco.
// With a terminal attached, neither is touched.
func TestAnAgentAboutToWaitOnNoTerminal(t *testing.T) {
	for agent, question := range map[string]string{"claude": "AskUserQuestion", "codex": "request_user_input"} {
		vm := newIdleVM(t, 1800)
		dir := filepath.Dir(vm.script)
		told, detached := filepath.Join(dir, "told"), filepath.Join(dir, "detached")
		if err := os.WriteFile(filepath.Join(dir, "opeco-session"), []byte("#!/bin/sh\necho \"$@\" >> "+told+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		approval := event("PermissionRequest", "s1", map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": "rm -r build"}})
		asking := event("PreToolUse", "s1", map[string]any{"tool_name": question, "tool_input": map[string]any{}})

		if out := vm.hook(agent, approval) + vm.hook(agent, asking); out != "{}\n{}\n" {
			t.Fatalf("%s with a terminal attached: %q", agent, out)
		}
		if _, err := os.Stat(told); err == nil {
			t.Fatalf("%s: opeco was told with a terminal attached", agent)
		}

		if err := os.WriteFile(detached, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		if out := vm.hook(agent, approval); out != "{}\n" {
			t.Fatalf("%s decided an approval: %q", agent, out)
		}
		data, err := os.ReadFile(told)
		if err != nil || string(data) != `notify isotty: the agent waits in the terminal for your approval of Bash: {"command": "rm -r build"}`+"\n" {
			t.Fatalf("%s told %q %v", agent, data, err)
		}
		var refused struct {
			HookSpecificOutput struct{ PermissionDecision, PermissionDecisionReason string }
		}
		out := vm.hook(agent, asking)
		if err := json.Unmarshal([]byte(out), &refused); err != nil || refused.HookSpecificOutput.PermissionDecision != "deny" || !strings.Contains(refused.HookSpecificOutput.PermissionDecisionReason, "through opeco") {
			t.Fatalf("%s: %q %v", agent, out, err)
		}
	}
}

// Words of opeco's that the check does not know tell no session, and do
// not hold the power-off up.
func TestIdleStopGoesOnWhenOpecoSaysWhatIsNotKnown(t *testing.T) {
	vm := newIdleVM(t, 1800)
	if err := os.WriteFile(filepath.Join(filepath.Dir(vm.script), "opeco-session"), []byte("#!/bin/sh\necho '2 unread response(s) through 8'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	vm.hook("claude", event("UserPromptSubmit", "s1", nil))
	vm.hook("claude", event("Stop", "s1", nil))
	vm.age(time.Hour)
	vm.check()
	if said := vm.saidTo(); said != "" {
		t.Fatalf("said %q", said)
	}
	if !vm.poweredOff() {
		t.Fatal("words not known held the power-off up")
	}
}
