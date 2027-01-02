package isotty

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	readme "github.com/yazawa/isotty"
	"path/filepath"
	"strings"
	"time"

	"github.com/yazawa/isotty/internal/isotty/host/appstore"
	"github.com/yazawa/isotty/internal/isotty/host/aws"
	"github.com/yazawa/isotty/internal/isotty/host/bitbucket"
	"github.com/yazawa/isotty/internal/isotty/host/browser"
	"github.com/yazawa/isotty/internal/isotty/host/child"
	"github.com/yazawa/isotty/internal/isotty/host/dir"
	"github.com/yazawa/isotty/internal/isotty/host/dns"
	"github.com/yazawa/isotty/internal/isotty/host/docker"
	"github.com/yazawa/isotty/internal/isotty/host/epweave"
	"github.com/yazawa/isotty/internal/isotty/host/extcommand"
	"github.com/yazawa/isotty/internal/isotty/host/forwardrequest"
	"github.com/yazawa/isotty/internal/isotty/host/gas"
	"github.com/yazawa/isotty/internal/isotty/host/github"
	"github.com/yazawa/isotty/internal/isotty/host/gitlab"
	"github.com/yazawa/isotty/internal/isotty/host/gmail"
	"github.com/yazawa/isotty/internal/isotty/host/google"
	"github.com/yazawa/isotty/internal/isotty/host/guide"
	"github.com/yazawa/isotty/internal/isotty/host/open"
	"github.com/yazawa/isotty/internal/isotty/host/redmine"
	"github.com/yazawa/isotty/internal/isotty/host/sshhost"
	"github.com/yazawa/isotty/internal/isotty/host/syncrule"
	"github.com/yazawa/isotty/internal/isotty/host/wake"
	"github.com/yazawa/isotty/internal/isotty/host/xcode"
	"github.com/yazawa/isotty/internal/isotty/opeco"
	runtimecfg "github.com/yazawa/isotty/internal/isotty/runtime"
	vmcfg "github.com/yazawa/isotty/internal/isotty/vm"
)

// The steps of up. spec/ holds their specification in Lean: each step's
// effects (base, each, cond, rerun below) are generated into
// spec/Spec/Steps.lean, where Lean checks that no step undoes or fools
// another, in this order, for every configuration. What a step's check and
// command do is taken to be what its effects say.

// upWait bounds the wait for what an earlier, interrupted up left running.
const upWait = 10 * time.Minute

// upEnv is what the steps of one up share.
type upEnv struct {
	a           *App
	cfg         Config
	state       *State
	conn        vmcfg.GCPConnection
	status      string
	ignoreLeft  bool
	homeArchive []byte
	hasHome     bool
	archives    []string
	// auths are the saved homes of the agents, with the paths they hold.
	auths       []savedAuth
	postInstall bool
	// timeZone is the host's time zone by name, or "" when it tells none.
	timeZone string
	// session is the one connection the steps reach the VM over, opened at
	// the first of them that does.
	session *vmcfg.Session
	// background: the run does the steps the user did not wait for, after
	// the daemon took the project.
	background bool
}

type savedAuth struct {
	agent   string
	archive []byte
	paths   []string
}

// cond is when a step runs, in Go and in Lean.
type cond struct {
	lean  string
	holds func(e *upEnv) bool
}

var always = cond{"", func(*upEnv) bool { return true }}

type stepKind int

const (
	// A step of spec/Spec/Model.lean's `step`.
	kindStep stepKind = iota
	// A step of `perName`: one thing per name the configuration lists.
	kindPerName
	// A step written by hand in spec/Spec/Model.lean, named by special.
	kindSpecial
	// Not a step of the specification: it reads, waits or fails, and makes
	// nothing.
	kindPrepare
)

type upStep struct {
	label string
	// tag names the step's processes in the VM; one word.
	tag  string
	kind stepKind
	// The step's effects, as Lean terms: base and, for each agent `a`, each.
	base, each []string
	// host: the host does the step; any other is done in the VM, and so
	// needs the VM. needs: the kinds of thing, as Lean terms, that another
	// step must have made for this one to be done at all.
	host  bool
	needs []string
	// first: the user waits for the step before they are let into the VM.
	first bool
	// perName: the kind, the constructor and the configuration's field.
	perName [3]string
	special string
	cond    cond
	// rerun: run on every up. Otherwise the step runs unless inPlace says
	// that what it makes is there.
	rerun   bool
	inPlace func(e *upEnv) (bool, error)
	run     func(e *upEnv) error
	// ownPhases: run shows its own progress.
	ownPhases bool
}

// inVM observes a step in the VM with a check that holds when it is done.
func inVM(check func(e *upEnv) (string, error)) func(e *upEnv) (bool, error) {
	return func(e *upEnv) (bool, error) {
		command, err := check(e)
		if err != nil {
			return false, err
		}
		return e.holds(command)
	}
}

// remote runs a command in the VM over the steps' session and returns its
// output. A connection of its own for each command would cost a start of
// gcloud and an SSH handshake every time.
func (e *upEnv) remote(command string, input []byte) (string, error) {
	if err := e.openSession(0); err != nil {
		return "", err
	}
	out, stderr, err := e.session.RunBoth(command, input)
	if e.a.debug {
		fmt.Fprint(e.a.stdout, out)
		fmt.Fprint(e.a.stderr, stderr)
	}
	return out, err
}

// openSession opens the steps' session unless it is open, trying again for
// up to wait while the VM does not answer yet.
func (e *upEnv) openSession(wait time.Duration) error {
	if e.session != nil {
		return nil
	}
	deadline := time.Now().Add(wait)
	for {
		session, err := vmcfg.OpenGCPSession(e.conn)
		if err == nil {
			e.session = session
			return nil
		}
		if !time.Now().Before(deadline) {
			return err
		}
		time.Sleep(5 * time.Second)
	}
}

// closeSession ends the steps' session, when one was opened.
func (e *upEnv) closeSession() error {
	if e.session == nil {
		return nil
	}
	session := e.session
	e.session = nil
	return session.Close()
}

func (e *upEnv) vm(tag, command string) error {
	return e.vmInput(tag, command, nil)
}

func (e *upEnv) vmInput(tag, command string, input []byte) error {
	_, err := e.remote(runtimecfg.TagUpStep(tag, command), input)
	return err
}

// target reaches the VM over the steps' session, for what takes a target.
func (e *upEnv) target() runtimecfg.RemoteTarget {
	target := e.a.auditTarget(e.conn)
	target.Run = func(command string, _ bool) error {
		_, err := e.remote(command, nil)
		return err
	}
	target.Capture = func(command string) (string, error) { return e.remote(command, nil) }
	return target
}

// holds tells whether a check holds in the VM.
func (e *upEnv) holds(check string) (bool, error) {
	out, err := e.remote(fmt.Sprintf("if %s; then echo yes; else echo no; fi", check), nil)
	if err != nil {
		return false, err
	}
	switch strings.TrimSpace(out) {
	case "yes":
		return true, nil
	case "no":
		return false, nil
	}
	return false, fmt.Errorf("unexpected answer to a check in the VM: %q", out)
}

func agentsCond() cond {
	return cond{"(!·.agents.isEmpty)", func(e *upEnv) bool { return len(e.cfg.Runtime.Agents) > 0 }}
}

// hostClientStep installs the client of a host relay the project pins.
func hostClientStep(name, label string, pinned func(Config) bool, extra []string, each []string,
	command func(cfg Config) string) upStep {
	return upStep{
		label: label, tag: name, kind: kindStep,
		base:  append([]string{".client ." + name, ".keepalive"}, extra...),
		each:  each,
		cond:  cond{fmt.Sprintf("(fun cfg => decide (.%s ∈ cfg.clients))", name), func(e *upEnv) bool { return pinned(e.cfg) }},
		rerun: true,
		run:   func(e *upEnv) error { return e.vm(name, command(e.cfg)) },
	}
}

// asFirst is the step as one the user waits for.
func (step upStep) asFirst() upStep {
	step.first = true
	return step
}

// extcommandStep installs the client, a link to it for each command the
// host registered and each one's skill, read again from the host.
func extcommandStep() upStep {
	step := hostClientStep("extcommand", "Installing external commands", func(c Config) bool { return c.Extcommand != nil }, nil,
		[]string{".skill a .extcommand"}, nil)
	step.run = func(e *upEnv) error {
		command, err := extcommand.SetupCommand(*e.cfg.Extcommand, e.cfg.Runtime.Agents)
		if err != nil {
			return err
		}
		return e.vm("extcommand", command)
	}
	return step
}

// sshHostStep installs the SSH host client, and hands the VM the keys of
// the machines on its standard input rather than on the command line.
func sshHostStep() upStep {
	step := hostClientStep("ssh", "Setting up SSH hosts", func(c Config) bool { return c.SSH != nil }, nil,
		[]string{".skill a .ssh"}, nil)
	step.run = func(e *upEnv) error {
		input, err := sshhost.SetupInput(*e.cfg.SSH, e.cfg.HomeDir, e.cfg.ProjectHash)
		if err != nil {
			return err
		}
		return e.vmInput("ssh", sshhost.SetupCommand(e.cfg.Runtime.Agents), input)
	}
	return step
}

var mergeScriptRes = []string{".mergeScript", `.pkg "python3-tomli-w"`}

func upSteps() []upStep {
	agents := func(e *upEnv) []string { return e.cfg.Runtime.Agents }
	return []upStep{
		// What the user starting the agent needs, and what is promised of the
		// session from its start: the user waits for these, and for no other.
		// Spec/Acts.lean checks that they are exactly those.
		{label: "Making the VM run", first: true, host: true, tag: "vm", kind: kindStep, base: []string{".vm", ".hostState"}, cond: always,
			inPlace: func(e *upEnv) (bool, error) {
				if e.status != vmcfg.GCPStatusRunning {
					return false, nil
				}
				return e.a.diskFits(e)
			},
			run:       func(e *upEnv) error { return e.a.makeVMRun(e) },
			ownPhases: true},
		{label: "Waiting for SSH", kind: kindPrepare, run: func(e *upEnv) error { return e.a.waitForVM(e) }},
		{label: "Saving local state", first: true, host: true, tag: "state", kind: kindStep, base: []string{".hostState"}, cond: always, rerun: true,
			run: func(e *upEnv) error { return SaveState(*e.state) }},
		{label: "Waiting for what an earlier up left running", kind: kindPrepare,
			run: func(e *upEnv) error { return e.a.waitForEarlierUp(e) }},
		{label: "Preparing the workspace", first: true, tag: "workspace", kind: kindStep, base: []string{".workspace"}, cond: always,
			inPlace: inVM(func(e *upEnv) (string, error) { return runtimecfg.WorkspaceCheck(e.state.RemoteWorkspacePath), nil }),
			run: func(e *upEnv) error {
				return e.vm("workspace", runtimecfg.WorkspaceCommand(e.state.RemoteWorkspacePath))
			}},
		{label: "Installing Node.js", first: true, tag: "node", kind: kindStep, base: []string{".nodeRepo", `.pkg "nodejs"`},
			cond:    cond{"(·.node)", func(e *upEnv) bool { return runtimecfg.NeedsNodeRuntime(e.cfg.Runtime) }},
			inPlace: inVM(func(e *upEnv) (string, error) { return runtimecfg.NodeCheck(e.cfg.Runtime), nil }),
			run:     func(e *upEnv) error { return e.vm("node", runtimecfg.NodeBootstrapCommand(e.cfg.Runtime)) }},
		{label: "Installing agents", first: true, needs: []string{".nodeRepo"}, tag: "agents", kind: kindStep, each: []string{".agentCli a"}, cond: agentsCond(),
			inPlace: inVM(func(e *upEnv) (string, error) { return runtimecfg.AgentCheck(e.cfg.Runtime) }),
			run: func(e *upEnv) error {
				command, err := runtimecfg.AgentBootstrapCommand(e.cfg.Runtime)
				if err != nil {
					return err
				}
				return e.vm("agents", command)
			}},
		{label: "Restoring saved agent homes", first: true, kind: kindSpecial, special: "restoreT", run: func(e *upEnv) error { return e.a.restoreAgentHomes(e) }},
		// After the restore: copied before it, ~/.isotty/home would create
		// ~/.claude and the restore would take the saved home as there.
		{label: "Copying the host's home files", first: true, kind: kindSpecial, special: "homeT", run: func(e *upEnv) error {
			if !e.hasHome {
				return nil
			}
			return e.a.runPhase("Copying %s into the VM home", func() error {
				return e.vmInput("home", runtimecfg.UnpackHomeCommand(), e.homeArchive)
			}, runtimecfg.HomeFilesDir(e.cfg.HomeDir))
		}},
		{label: "Refreshing SSH config", first: true, host: true, needs: []string{".vm"}, tag: "ssh-config", kind: kindStep, base: []string{".sshConfig"}, cond: always, rerun: true,
			run: func(e *upEnv) error {
				return vmcfg.RefreshGCPSSHConfig(vmcfg.GCPConnection{
					ProjectID: e.state.GCPProjectID, Zone: e.state.Zone, InstanceName: e.state.InstanceName,
					SSHConfigPath: e.state.SSHConfigPath,
				}, e.a.debug)
			}},
		{label: "Configuring audit", first: true, tag: "auditd", kind: kindStep, base: []string{".auditd"}, cond: always, rerun: true,
			run: func(e *upEnv) error { return runtimecfg.ConfigureAudit(e.target(), e.a.debug) }},
		{label: "Setting the time zone", first: true, tag: "timezone", kind: kindStep, base: []string{".timezone"},
			cond:    cond{"(·.timezone)", func(e *upEnv) bool { return e.timeZone != "" }},
			inPlace: inVM(func(e *upEnv) (string, error) { return runtimecfg.TimeZoneCheck(e.timeZone), nil }),
			run:     func(e *upEnv) error { return e.vm("timezone", runtimecfg.TimeZoneCommand(e.timeZone)) }},
		{label: "Preparing tmux", first: true, tag: "tmux", kind: kindStep, base: []string{`.pkg "tmux"`, ".tmuxConf"}, cond: always, rerun: true,
			run: func(e *upEnv) error { return e.vm("tmux", runtimecfg.TmuxSetupCommand()) }},
		{label: "Making the VM stop without agent work", first: true, tag: "idle", kind: kindStep, base: append([]string{".client .idle"}, mergeScriptRes...),
			each: []string{".hook a .idle"}, cond: agentsCond(), rerun: true,
			run: func(e *upEnv) error {
				idle, err := LoadIdleConfig(e.cfg.HomeDir)
				if err != nil {
					return err
				}
				return e.vm("idle", runtimecfg.IdleStopCommand(e.cfg.Runtime.Agents, idle.Stop(), idle.Notice(), opeco.SessionClientPath, opeco.SessionDir, wake.ClientPath, epweave.ClientPath))
			}},
		{label: "Installing wake client", first: true, tag: "wake", kind: kindStep, base: []string{".client .wake"}, each: []string{".skill a .wake"},
			cond: agentsCond(), rerun: true,
			run: func(e *upEnv) error { return e.vm("wake", wake.SetupCommand(e.cfg.Runtime.Agents)) }},
		{label: "Installing sync status client", first: true, tag: "sync", kind: kindStep, base: append([]string{".client .sync"}, mergeScriptRes...),
			each: []string{".skill a .sync", ".hook a .sync"}, cond: always, rerun: true,
			run: func(e *upEnv) error { return e.vm("sync", runtimecfg.SyncClientCommand(e.cfg.Runtime.Agents)) }},
		// What an agent starts at its own start: the MCP servers registered with it.
		hostClientStep("epweave", "Installing ep_weave client", func(c Config) bool { return c.Epweave != nil }, mergeScriptRes,
			[]string{".skill a .epweave", ".mcp a .epweave"},
			func(c Config) string { return epweave.SetupCommand(*c.Epweave, c.Runtime.Agents) }).asFirst(),
		// opeco shows its pairing page with the opener, as the session starts.
		{label: "Installing browser opener", first: true, tag: "open", kind: kindStep, base: []string{".client .open"}, each: []string{".skill a .open"},
			cond: always, rerun: true,
			run: func(e *upEnv) error { return e.vm("open", open.SetupCommand(e.cfg.Runtime.Agents)) }},
		{label: "opeco", first: true, kind: kindSpecial, special: "opecoT", run: func(e *upEnv) error { return e.a.applyOpeco(e) }},
		// What the agent's own acts need, each its own: done once the user is
		// let in.
		{label: "Installing packages", tag: "apt", kind: kindPerName, perName: [3]string{".pkg", ".pkg", "pkgs"}, cond: always,
			inPlace: inVM(func(e *upEnv) (string, error) {
				return orTrue(e.cfg.Runtime.AptPackages, runtimecfg.AptCheck), nil
			}),
			run: func(e *upEnv) error {
				return e.vm("apt", runtimecfg.AptCommand(e.cfg.Runtime.AptPackages))
			}},
		{label: "Installing npm packages", needs: []string{".nodeRepo"}, tag: "npm", kind: kindPerName, perName: [3]string{".npmPkg", ".npmPkg", "npms"}, cond: always,
			inPlace: inVM(func(e *upEnv) (string, error) {
				return orTrue(e.cfg.Runtime.NpmPackages, func([]string) string { return runtimecfg.NpmCheck(e.cfg.Runtime) }), nil
			}),
			run: func(e *upEnv) error { return e.vm("npm", runtimecfg.NpmCommand(e.cfg.Runtime)) }},
		{label: "Installing Python", tag: "python", kind: kindStep, base: []string{".python"},
			cond:    cond{"(·.python)", func(e *upEnv) bool { return e.cfg.Runtime.PythonVersion != "" }},
			inPlace: inVM(func(e *upEnv) (string, error) { return runtimecfg.PythonCheck(e.cfg.Runtime), nil }),
			run:     func(e *upEnv) error { return e.vm("python", runtimecfg.PythonCommand(e.cfg.Runtime)) }},
		{label: "Installing pip requirements", needs: []string{".python"}, tag: "pip", kind: kindPerName, perName: [3]string{".pipPkg", ".pipPkg", "pips"}, cond: always,
			inPlace: inVM(func(e *upEnv) (string, error) {
				return orTrue(e.cfg.Runtime.PipPackages, func([]string) string { return runtimecfg.PipCheck(e.cfg.Runtime) }), nil
			}),
			run: func(e *upEnv) error { return e.vm("pip", runtimecfg.PipCommand(e.cfg.Runtime)) }},
		{label: "Installing container engines", tag: "container", kind: kindPerName, perName: [3]string{".container", ".container", "containers"}, cond: always,
			inPlace: inVM(func(e *upEnv) (string, error) { return runtimecfg.ContainerCheck(e.cfg.Runtime), nil }),
			run:     func(e *upEnv) error { return e.vm("container", runtimecfg.ContainerCommand(e.cfg.Runtime)) }},
		{label: "Restoring audit archives", tag: "audit-archives", kind: kindStep, base: []string{".auditArchives"}, each: []string{".skill a .audit"},
			cond:    cond{"(·.archives)", func(e *upEnv) bool { return len(e.archives) > 0 }},
			inPlace: inVM(func(e *upEnv) (string, error) { return runtimecfg.AuditArchivesCheck(e.archives, agents(e)), nil }),
			run:     func(e *upEnv) error { return e.a.restoreAuditArchives(e) }},
		{label: "Preparing SSH wrappers", host: true, tag: "ssh-wrappers", kind: kindStep, base: []string{".sshWrappers"}, cond: always, rerun: true,
			run: func(e *upEnv) error { return ensureSSHWrappers(*e.state) }},
		hostClientStep("github", "Installing GitHub client", func(c Config) bool { return c.GitHub != nil }, []string{`.pkg "git"`},
			[]string{".skill a .github"}, func(c Config) string { return github.SetupCommand(c.Runtime.Agents) }),
		hostClientStep("gitlab", "Installing GitLab client", func(c Config) bool { return c.GitLab != nil }, []string{`.pkg "git"`},
			[]string{".skill a .gitlab"}, func(c Config) string { return gitlab.SetupCommand(c.Runtime.Agents) }),
		hostClientStep("bitbucket", "Installing Bitbucket client", func(c Config) bool { return c.Bitbucket != nil }, []string{`.pkg "git"`},
			[]string{".skill a .bitbucket"}, func(c Config) string { return bitbucket.SetupCommand(c.Runtime.Agents) }),
		hostClientStep("redmine", "Installing Redmine client", func(c Config) bool { return c.Redmine != nil }, nil,
			[]string{".skill a .redmine"}, func(c Config) string { return redmine.SetupCommand(c.Runtime.Agents) }),
		hostClientStep("gmail", "Installing Gmail client", func(c Config) bool { return c.Gmail != nil }, nil,
			[]string{".skill a .gmail"}, func(c Config) string { return gmail.SetupCommand(c.Runtime.Agents) }),
		hostClientStep("dir", "Installing directory client", func(c Config) bool { return c.Dir != nil }, nil,
			[]string{".skill a .dir"}, func(c Config) string { return dir.SetupCommand(c.Runtime.Agents) }),
		hostClientStep("appstore", "Installing App Store Connect client", func(c Config) bool { return c.AppStore != nil }, nil,
			[]string{".skill a .appstore"}, func(c Config) string { return appstore.SetupCommand(c.Runtime.Agents) }),
		hostClientStep("docker", "Installing Docker client", func(c Config) bool { return c.Docker != nil }, nil,
			[]string{".skill a .docker"}, func(c Config) string { return docker.SetupCommand(c.Runtime.Agents) }),
		hostClientStep("google", "Installing Google client", func(c Config) bool { return c.Google != nil }, nil,
			[]string{".skill a .google"}, func(c Config) string { return google.SetupCommand(c.Runtime.Agents) }),
		hostClientStep("aws", "Installing AWS client", func(c Config) bool { return c.AWS != nil }, nil,
			[]string{".skill a .aws"}, func(c Config) string { return aws.SetupCommand(c.Runtime.Agents) }),
		hostClientStep("gas", "Installing Apps Script client", func(c Config) bool { return c.GAS != nil }, nil,
			[]string{".skill a .gas"}, func(c Config) string { return gas.SetupCommand(c.Runtime.Agents) }),
		hostClientStep("dns", "Installing DNS client", func(c Config) bool { return c.DNS != nil }, nil,
			[]string{".skill a .dns"}, func(c Config) string { return dns.SetupCommand(c.Runtime.Agents) }),
		hostClientStep("child", "Installing child VM client", func(c Config) bool { return c.Children != nil }, nil,
			[]string{".skill a .child"}, func(c Config) string { return child.SetupCommand(c.Runtime.Agents) }),
		hostClientStep("xcode", "Installing Xcode client", func(c Config) bool { return c.Xcode != nil }, nil,
			[]string{".skill a .xcode"}, func(c Config) string { return xcode.SetupCommand(c.Runtime.Agents) }),
		sshHostStep(),
		hostClientStep("browser", "Installing browser client", func(c Config) bool { return c.Browser != nil }, nil,
			[]string{".skill a .browser"}, func(c Config) string { return browser.SetupCommand(c.Runtime.Agents) }),
		extcommandStep(),
		{label: "Making the agents ring the terminal bell", tag: "notify", kind: kindStep, base: mergeScriptRes,
			each: []string{".notifySetting a"}, cond: agentsCond(), rerun: true,
			run: func(e *upEnv) error { return e.vm("notify", runtimecfg.NotifyCommand(e.cfg.Runtime.Agents)) }},
		{label: "Installing forward client", tag: "forward", kind: kindStep, base: []string{".client .forward"}, each: []string{".skill a .forward"},
			cond: always, rerun: true,
			run: func(e *upEnv) error { return e.vm("forward", forwardrequest.SetupCommand(e.cfg.Runtime.Agents)) }},
		{label: "Installing the guide to isotty", tag: "guide", kind: kindStep, base: []string{".client .guide"}, each: []string{".skill a .guide"},
			cond: always, rerun: true,
			run: func(e *upEnv) error {
				return e.vm("guide", guide.SetupCommand(e.cfg.Runtime.Agents, readme.Text, usageText()))
			}},
		{label: "Installing runtime client", tag: "runtime", kind: kindStep, base: []string{".client .runtime"}, each: []string{".skill a .runtime"},
			cond: always, rerun: true,
			run: func(e *upEnv) error {
				return e.vm("runtime", runtimecfg.RuntimeClientCommand(e.cfg.Runtime.Agents, e.state.RemoteWorkspacePath))
			}},
		// up does not wait for the sync: the attach tells the VM how it stands.
		{label: "Starting sync session", host: true, needs: []string{".vm", ".sshConfig", ".sshWrappers", ".workspace"}, tag: "mutagen", kind: kindStep, base: []string{".mutagen"}, cond: always, rerun: true,
			run: func(e *upEnv) error {
				rules, err := syncrule.Load(e.cfg.HomeDir, e.cfg.ProjectHash)
				if err != nil {
					return err
				}
				if err := recreateMutagenSession(*e.state, rules, e.a.debug); err != nil {
					return err
				}
				data, err := json.Marshal(syncReport{Status: "starting"})
				if err != nil {
					return err
				}
				if _, err := e.remote(runtimecfg.SyncStateCommand(), data); err != nil {
					return err
				}
				if !e.background {
					return nil
				}
				// The daemon reported on the session this one replaces, and
				// stopped if that one was done: it starts again on a reload.
				return reloadProject(e.cfg.HomeDir, e.cfg.ProjectHash)
			}},
		{label: "Running post-install script", needs: []string{".mutagen"}, tag: "post-install", kind: kindStep, base: []string{".postInstall"},
			cond:  cond{"(·.postInstall)", func(e *upEnv) bool { return e.postInstall }},
			rerun: true, ownPhases: true,
			run: func(e *upEnv) error { return e.a.runPostInstall(e) }},
	}
}

func orTrue(items []string, check func([]string) string) string {
	if len(items) == 0 {
		return "true"
	}
	return check(items)
}

// runUpSteps runs each step of up whose condition holds and that is not
// already in place.
// upPart is which of up's steps a run does.
type upPart int

const (
	// upAll: every step, with the user waiting for all of them.
	upAll upPart = iota
	// upFirst: the steps the user waits for before they are let in.
	upFirst
	// upRest: the others, done in the background once the user is in.
	upRest
)

// restFrom is the place of the first step the user does not wait for.
func restFrom(steps []upStep) int {
	for i, step := range steps {
		if step.kind != kindPrepare && !step.first {
			return i
		}
	}
	return len(steps)
}

// name is what a step's work is called to the agent in the VM.
func (step upStep) name() string {
	if step.tag != "" {
		return step.tag
	}
	return step.label
}

// pending names the steps from place i on that this configuration runs.
func pending(e *upEnv, steps []upStep, i int) []string {
	names := []string{}
	for _, step := range steps[i:] {
		if step.kind == kindSpecial || step.cond.holds(e) {
			names = append(names, step.name())
		}
	}
	return names
}

// tellSetup tells the VM how its setup stands, for isotty-sync there.
func (e *upEnv) tellSetup(state runtimecfg.SetupState) error {
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	_, err = e.remote(runtimecfg.SetupStateCommand(), data)
	return err
}

func (a *App) runUpSteps(e *upEnv, part upPart) error {
	steps := upSteps()
	rest := restFrom(steps)
	for i, step := range steps {
		if part == upFirst && i >= rest {
			break
		}
		// The waits are done by whoever runs steps: each needs the VM.
		if part == upRest && i < rest && step.kind != kindPrepare {
			continue
		}
		if part == upRest && i >= rest {
			if err := e.tellSetup(runtimecfg.SetupState{State: runtimecfg.SetupRunning, Pending: pending(e, steps, i), Now: step.label}); err != nil {
				return err
			}
		}
		if err := a.runUpStep(e, step); err != nil {
			if part == upRest && i >= rest {
				return a.setupFailed(e, step, err)
			}
			return err
		}
	}
	switch part {
	case upFirst:
		return e.tellSetup(runtimecfg.SetupState{State: runtimecfg.SetupRunning, Pending: pending(e, steps, rest)})
	default:
		return e.tellSetup(runtimecfg.SetupState{State: runtimecfg.SetupDone})
	}
}

// setupFailed tells the VM that the setup stopped at step, over a new
// session, since the failure may be the old one's end. The agent there is
// who can tell the human: the up that could have is gone from the terminal.
func (a *App) setupFailed(e *upEnv, step upStep, failure error) error {
	closeErr := e.closeSession()
	tellErr := e.tellSetup(runtimecfg.SetupState{State: runtimecfg.SetupFailed, FailedStep: step.label, Error: failure.Error()})
	return errors.Join(fmt.Errorf("%s: %w", step.label, failure), closeErr, tellErr)
}

func (a *App) runUpStep(e *upEnv, step upStep) error {
	if step.kind == kindPrepare || step.kind == kindSpecial {
		return step.run(e)
	}
	if !step.cond.holds(e) {
		return nil
	}
	if !step.rerun {
		done, err := step.inPlace(e)
		if err != nil {
			return fmt.Errorf("%s: %w", step.label, err)
		}
		if done {
			a.phase("%s: in place", step.label)
			return nil
		}
	}
	if step.ownPhases {
		return step.run(e)
	}
	return a.runPhase("%s", func() error { return step.run(e) }, step.label)
}

func (a *App) makeVMRun(e *upEnv) error {
	cfg, state := e.cfg, e.state
	switch e.status {
	case "":
		if err := a.runPhase("Creating VM %s", func() error {
			return vmcfg.CreateGCPInstance(vmcfg.GCPInstanceSpec{
				ProjectID:    cfg.GCPProjectID,
				Zone:         cfg.Zone,
				ProjectHash:  cfg.ProjectHash,
				MachineType:  *cfg.VM.GCP.MachineType,
				BootDiskSize: *cfg.VM.GCP.BootDiskSize,
				ImageFamily:  *cfg.VM.GCP.ImageFamily,
				ImageProject: *cfg.VM.GCP.ImageProject,
			}, state.InstanceName, a.debug)
		}, state.InstanceName); err != nil {
			return err
		}
	case vmcfg.GCPStatusTerminated:
		if err := a.runPhase("Starting VM %s", func() error {
			return vmcfg.StartGCPInstance(e.conn, a.debug)
		}, state.InstanceName); err != nil {
			return err
		}
	}
	// Written before anything else, so that `down` can clean up after an up
	// that fails from here on.
	if err := SaveState(*state); err != nil {
		return err
	}
	if e.status == "" {
		return nil
	}
	fits, err := a.diskFits(e)
	if err != nil || fits {
		return err
	}
	return a.growDisk(e)
}

// diskFits tells whether the boot disk is as large as the configuration
// asks. A larger one fits: GCP cannot shrink a disk, and the VM works on
// it, so up says so and goes on.
func (a *App) diskFits(e *upEnv) (bool, error) {
	want, err := vmcfg.DiskSizeGB(*e.cfg.VM.GCP.BootDiskSize)
	if err != nil {
		return false, err
	}
	_, have, err := vmcfg.GCPBootDisk(e.conn)
	if err != nil {
		return false, fmt.Errorf("read the boot disk: %w", err)
	}
	if have > want {
		fmt.Fprintf(a.stderr, "warning: the boot disk is %dGB, larger than the %dGB configured; GCP cannot shrink a disk, and `isotty down` then `isotty up` makes the VM again at the configured size\n", have, want)
	}
	return have >= want, nil
}

// growDisk grows the boot disk of the running VM to its configured size,
// and the root partition and file system with it, without stopping it.
func (a *App) growDisk(e *upEnv) error {
	want, err := vmcfg.DiskSizeGB(*e.cfg.VM.GCP.BootDiskSize)
	if err != nil {
		return err
	}
	disk, have, err := vmcfg.GCPBootDisk(e.conn)
	if err != nil {
		return fmt.Errorf("read the boot disk: %w", err)
	}
	if err := a.runPhase("Growing the boot disk from %dGB to %dGB", func() error {
		return vmcfg.ResizeGCPDisk(e.conn, disk, want, a.debug)
	}, have, want); err != nil {
		return err
	}
	if err := a.runPhase("Waiting for SSH", func() error { return vmcfg.WaitForGCPSSH(e.conn) }); err != nil {
		return err
	}
	if err := a.runPhase("Growing the root file system", func() error {
		_, err := e.remote(vmcfg.GrowRootFilesystemCommand, nil)
		return err
	}); err != nil {
		return err
	}
	event, err := runtimecfg.NewDiskVMEvent(e.cfg.ProjectHash, have, want)
	if err != nil {
		return err
	}
	return runtimecfg.RecordVMEvent(e.target(), event, a.debug)
}

func (a *App) waitForVM(e *upEnv) error {
	// The session the steps use is the wait: once it opens, SSH answers.
	if err := a.runPhase("Waiting for SSH", func() error { return e.openSession(2 * time.Minute) }); err != nil {
		return err
	}
	workspacePath, err := vmcfg.GetGCPWorkspacePath(e.conn)
	if err != nil {
		return err
	}
	e.state.RemoteWorkspacePath = workspacePath
	return nil
}

// waitForEarlierUp waits for what an earlier, interrupted up left running
// in the VM: the specification assumes that an up starts after it.
func (a *App) waitForEarlierUp(e *upEnv) error {
	deadline := time.Now().Add(upWait)
	shown := ""
	for {
		out, err := e.remote(runtimecfg.RunningUpStepsCommand(), nil)
		if err != nil {
			return fmt.Errorf("look for what an earlier up left running: %w", err)
		}
		running, err := runtimecfg.ParseRunningUpSteps(out)
		if err != nil {
			return err
		}
		if len(running) == 0 {
			return nil
		}
		list := describeRunning(running)
		if e.ignoreLeft {
			fmt.Fprintf(a.stderr, "warning: going on beside what an earlier up left running; the steps of this up may not reach their result:\n%s", list)
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("an earlier up still runs in the VM after %s:\n%s`isotty up --ignore-running` goes on without waiting", upWait, list)
		}
		if list != shown {
			fmt.Fprintf(a.stdout, "==> Waiting for what an earlier up left running:\n%s", list)
			shown = list
		}
		time.Sleep(5 * time.Second)
	}
}

func describeRunning(running []runtimecfg.RunningUpStep) string {
	var b strings.Builder
	for _, r := range running {
		fmt.Fprintf(&b, "    %s: pid %d, %s\n", r.Step, r.PID, time.Duration(r.Seconds)*time.Second)
	}
	return b.String()
}

// restoreAgentHomes restores, for each agent the host saved a home of,
// the saved paths that are absent from the VM.
func (a *App) restoreAgentHomes(e *upEnv) error {
	for _, auth := range e.auths {
		done, err := e.holds(runtimecfg.AgentHomeCheck(auth.paths))
		if err != nil {
			return err
		}
		if done {
			continue
		}
		if err := a.runPhase("Restoring %s login state", func() error {
			return e.vmInput("restore-"+auth.agent, runtimecfg.RestoreAgentHomeCommand(auth.agent), auth.archive)
		}, auth.agent); err != nil {
			return fmt.Errorf("restore %s login state: %w", auth.agent, err)
		}
	}
	return nil
}

func (a *App) restoreAuditArchives(e *upEnv) error {
	for _, archive := range e.archives {
		stream, err := runtimecfg.OpenAuditArchive(e.cfg.HomeDir, archive)
		if err != nil {
			return err
		}
		var buf bytes.Buffer
		_, err = buf.ReadFrom(stream)
		stream.Close()
		if err != nil {
			return fmt.Errorf("read %s: %w", filepath.Base(archive), err)
		}
		if err := e.vmInput("audit-archives", runtimecfg.RestoreAuditArchiveCommand(e.cfg.Runtime.Agents), buf.Bytes()); err != nil {
			return fmt.Errorf("restore audit archive %s: %w", filepath.Base(archive), err)
		}
	}
	return nil
}

func (a *App) applyOpeco(e *upEnv) error {
	if opeco.Active(e.cfg.Runtime.Agents, e.cfg.Opeco) {
		return a.runPhase("Installing opeco (QR page on port %d)", func() error {
			command, err := opeco.SetupCommand(e.cfg.Runtime.Agents, e.state.OpecoQRPort, e.cfg.Opeco.Persist(), e.state.ProjectPath)
			if err != nil {
				return err
			}
			return e.vm("opeco", command)
		}, e.state.OpecoQRPort)
	}
	if len(e.cfg.Runtime.Agents) == 0 {
		return nil
	}
	return a.runPhase("Removing opeco", func() error { return e.vm("opeco", opeco.RemoveCommand()) })
}

// runPostInstall runs the project's script on every up, on the synced
// workspace it reads.
func (a *App) runPostInstall(e *upEnv) error {
	if err := a.runPhase("Waiting for the sync, which the post-install script reads", func() error {
		return flushMutagenSession(*e.state)
	}); err != nil {
		return err
	}
	return e.vm("post-install", runtimecfg.PostInstallCommand(e.state.RemoteWorkspacePath))
}
