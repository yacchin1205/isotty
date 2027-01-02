package isotty

import (
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/yazawa/isotty/internal/isotty/host/wake"
	runtimecfg "github.com/yazawa/isotty/internal/isotty/runtime"
)

func (a *App) runSchedule(args []string) error {
	if len(args) == 0 {
		return errors.New("schedule requires a subcommand: enable, disable, show, status or rerun")
	}
	fs := flag.NewFlagSet("schedule "+args[0], flag.ContinueOnError)
	fs.SetOutput(a.stderr)
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("schedule %s does not accept arguments", args[0])
	}
	homeDir, err := isottyHome()
	if err != nil {
		return err
	}
	switch args[0] {
	case "status":
		return a.scheduleStatus(homeDir)
	case "rerun":
		return a.rerunSchedule(homeDir)
	}
	projectPath, err := filepath.Abs(".")
	if err != nil {
		return err
	}
	projectHash := hashProjectPath(projectPath)
	switch args[0] {
	case "show":
		enabled, err := wake.Enabled(homeDir, projectHash)
		if err != nil {
			return err
		}
		if !enabled {
			fmt.Fprintf(a.stdout, "The agents of %s may not have their VM started by a wake; `isotty schedule enable` allows it.\n", projectPath)
			return nil
		}
		fmt.Fprintf(a.stdout, "The agents of %s may have their VM started by a wake; `isotty schedule disable` withdraws it.\n", projectPath)
		_, err = a.printWakes(homeDir, projectHash)
		return err
	case "enable":
		if err := wake.Enable(homeDir, projectHash, projectPath); err != nil {
			return err
		}
		fmt.Fprintf(a.stdout, "The agents of %s may now have their VM started by a wake; the isotty daemon serves it.\n", projectPath)
		return nil
	case "disable":
		if err := wake.Disable(homeDir, projectHash); err != nil {
			return err
		}
		fmt.Fprintf(a.stdout, "The agents of %s no longer have their VM started by a wake; its wakes are forgotten.\n", projectPath)
		return nil
	}
	return fmt.Errorf("unknown schedule subcommand %q", args[0])
}

// scheduleStatus tells what the wakes stand at: whether the daemon serves
// them, and for each the time it is due and what became of its last try,
// so a wake that failed, or was given up, is seen on the host.
func (a *App) scheduleStatus(homeDir string) error {
	if _, err := daemonStatus(homeDir); err != nil {
		fmt.Fprintf(a.stdout, "Daemon: %v; no wake is delivered until `isotty up` or `isotty daemon restart` starts it\n", err)
	} else {
		fmt.Fprintln(a.stdout, "Daemon: running, delivering the due wakes")
	}
	consents, err := wake.Consents(homeDir)
	if err != nil {
		return err
	}
	if len(consents) == 0 {
		fmt.Fprintln(a.stdout, "No project takes wakes.")
	}
	failed := false
	for _, consent := range consents {
		fmt.Fprintln(a.stdout)
		fmt.Fprintln(a.stdout, consent.ProjectPath)
		projectFailed, err := a.printWakes(homeDir, consent.ProjectHash)
		if err != nil {
			return err
		}
		failed = failed || projectFailed
	}
	if failed {
		fmt.Fprintln(a.stdout, "\n`isotty schedule rerun` makes the wakes whose last try failed due now.")
	}
	return nil
}

// printWakes lists a project's wakes, and tells whether the last try of
// one failed.
func (a *App) printWakes(homeDir, projectHash string) (failed bool, err error) {
	requests, err := wake.Load(homeDir, projectHash)
	if err != nil {
		return false, err
	}
	if len(requests) == 0 {
		fmt.Fprintln(a.stdout, "  no wakes")
		return false, nil
	}
	logins, err := wakeLogins(homeDir, projectHash)
	if err != nil {
		return false, err
	}
	for _, r := range requests {
		fmt.Fprintf(a.stdout, "  %s  %s  %s %s  %s\n", r.ID, describeWakeTime(r), r.Agent, r.Session, oneLine(r.Prompt, 60))
		if r.Last != nil {
			state := "last"
			if r.Last.Failed {
				state, failed = "last failed", true
			}
			fmt.Fprintf(a.stdout, "      %s %s: %s\n", state, r.Last.At.Local().Format("01/02 15:04"), oneLine(r.Last.Text, 200))
		}
		for _, l := range logins {
			if !r.GivenUp && r.At.After(time.Now()) && l.Ends().Before(r.At) {
				fmt.Fprintf(a.stdout, "      %s, before this wake; `%s` after %s lasts until it\n", describeShortLogin(l), l.Again, r.At.Add(-l.Lasts).Local().Format("01/02 15:04"))
			}
		}
	}
	return failed, nil
}

func describeWakeTime(r wake.Request) string {
	at := r.At.Local().Format("01/02 15:04")
	every := ""
	if r.Cron != "" {
		every = fmt.Sprintf("every %q, ", r.Cron)
	}
	switch {
	case r.GivenUp:
		return fmt.Sprintf("%sgiven up after %d hours of tries", every, int(wake.MaxFailing.Hours()))
	case !r.FailingSince.IsZero():
		return fmt.Sprintf("%sfailing since %s, trying again %s", every, r.FailingSince.Local().Format("01/02 15:04"), at)
	case r.Cron != "":
		return every + "next " + at
	}
	return "at " + at
}

// oneLine shortens text to one line of at most n runes.
func oneLine(text string, n int) string {
	runes := []rune(strings.Join(strings.Fields(text), " "))
	if len(runes) <= n {
		return string(runes)
	}
	return string(runes[:n-1]) + "…"
}

// rerunSchedule makes every wake whose last try failed due now; the daemon
// delivers it as any due wake.
func (a *App) rerunSchedule(homeDir string) error {
	consents, err := wake.Consents(homeDir)
	if err != nil {
		return err
	}
	total := 0
	for _, consent := range consents {
		n, err := wake.Rerun(homeDir, consent.ProjectHash, time.Now())
		if err != nil {
			return err
		}
		total += n
	}
	if total == 0 {
		fmt.Fprintln(a.stdout, "No wake's last try failed.")
		return nil
	}
	if _, err := daemonStatus(homeDir); err != nil {
		return fmt.Errorf("%d wakes are due now, but %w; `isotty daemon restart` starts it", total, err)
	}
	fmt.Fprintf(a.stdout, "%d wakes are due now; the isotty daemon tries them within %d seconds, and `isotty schedule status` tells how it went.\n", total, int(daemonPoll.Seconds()))
	return nil
}

// wakeRetry is how long a project whose wake failed waits before the next
// try, so that a VM that cannot start is not started every poll.
const wakeRetry = 10 * time.Minute

// wakeBusy is isotty-wake deliver's exit status for a conversation that
// still has work.
const wakeBusy = 75

// wakeRecordError is a wake that was delivered but could not be recorded:
// the human is not to be told it failed.
type wakeRecordError struct{ err error }

func (e wakeRecordError) Error() string {
	return "the wake was delivered but not recorded: " + e.err.Error()
}

// deliverWake gives the prompt to the conversation in the VM and records
// what it did. A conversation that still has work, or waits for an
// approval, is not typed into: a recurring wake skips that time and a
// one-time one waits a while. A delivered wake is done: a one-time one
// forgotten, a recurring one moved to its next time.
func (a *App) deliverWake(target runtimecfg.RemoteTarget, projectHash, homeDir string, request wake.Request) error {
	command := strings.Join([]string{wake.ClientPath, "deliver", runtimecfg.ShellQuote(request.Agent), runtimecfg.ShellQuote(request.Session),
		base64.StdEncoding.EncodeToString([]byte(request.Prompt))}, " ")
	out, err := target.Capture(command)
	busy := err != nil && target.ExitCode(err) == wakeBusy
	result := strings.TrimSpace(out)
	switch {
	case busy && request.Cron != "":
		result = "skipped: the conversation still has work"
	case busy:
		result = fmt.Sprintf("postponed %d minutes: the conversation still has work", int(wakeRetry.Minutes()))
	case err != nil:
		result = err.Error()
	}
	if err != nil && !busy {
		// What is told of the failure is the caller's.
		event, eventErr := runtimecfg.NewWakeVMEvent(projectHash, "wake", request.Agent, request.Session, request.At, request.Prompt, result)
		if eventErr == nil {
			eventErr = runtimecfg.RecordVMEvent(target, event, a.debug)
		}
		return errors.Join(fmt.Errorf("deliver wake %s: %w", request.ID, err), eventErr)
	}
	var moved error
	now := time.Now()
	if busy && request.Cron == "" {
		moved = wake.Postpone(homeDir, projectHash, request.ID, now, now.Add(wakeRetry), result)
	} else {
		moved = wake.Done(homeDir, projectHash, request, now, result)
	}
	event, eventErr := runtimecfg.NewWakeVMEvent(projectHash, "wake", request.Agent, request.Session, request.At, request.Prompt, result)
	if eventErr == nil {
		eventErr = runtimecfg.RecordVMEvent(target, event, a.debug)
	}
	if eventErr != nil {
		return errors.Join(moved, wakeRecordError{eventErr})
	}
	return moved
}
