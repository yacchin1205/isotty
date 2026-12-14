# VM Design

The first IsoTTY backend is a disposable GCP VM created with `gcloud`.

## User Story

```bash
isotty up
isotty stop
isotty down
```

## Contract

* `up` creates or reuses one VM per project, starting it when `stop` left it stopped
* `attach` opens a tmux session named `isotty` in the workspace over `gcloud compute ssh`, attaching to it when it exists, so what runs there survives a detach or a dropped connection; it refuses a VM that is not running, since `up` is what starts one. It is a terminal and nothing more: the forwards and the host gateway are held by the [host daemon](FORWARD.md#the-host-daemon) while the VM runs, so any number of terminals attach alike, and closing one takes nothing from the agent. It says in one line how the daemon holds the project, so a human sees a missing gateway before an agent trips on it
* a connection that drops after the session ran three minutes is attached again, up to five times over some six minutes with growing waits between, so a network gone for minutes, as while a laptop moves between networks, is waited out and a short drop comes back at once; a session attached again that runs three minutes gets all five anew. A session that ends sooner after the first attach is not attached again: ssh ends with the same status for an authentication that fails, which no wait fixes. While attaching again, every failed try is followed by the next, since the session ran minutes before and a failure then is the network's; the bell rings when the last one fails. A dropped session leaves the terminal in the modes tmux set, mouse reporting among them, which tmux turns off only when it detaches; the attach turns them off, or the mouse would type escape sequences into the attach's messages and the shell after it
* while `attach` connects, a terminal shows a tide pool with a crab in it, after IsoTTY's logo; it is drawn on the host during a wait that passes anyway, not as a tmux popup in the session, which would take the keys typed ahead; a pipe or a file gets none of it, nor does `--debug`
* a terminal that attaches while another is attached joins the session as a grouped tmux session: the same windows, its own current window, gone when it detaches
* `attach --no-tmux`, or `tmux: false` in `~/.isotty/attach.yaml` on the host, gives a plain login shell; `up` installs tmux when the image lacks it and writes `/etc/tmux.conf`, which tells tmux to relay OSC 8 hyperlinks to the attached terminal: tmux relays them only to a terminal it knows takes them, which it tells from `TERM_PROGRAM`, and ssh does not carry that, so a link an agent prints would otherwise stop at tmux
* `stop` stops the VM and keeps its disk and the local state; the sync session ends with it
* `down` deletes the VM and removes local state, starting a stopped VM first to save the agents' logins and the audit log

## Identity

Each project maps to one stable VM name:

```text
isotty-<project-hash>
```

The hash is derived from the absolute project path.

## GCP Context

Project and zone are each resolved in this order:

1. `ISOTTY_GCP_PROJECT` / `ISOTTY_GCP_ZONE`
2. where the project was last brought up
3. active `gcloud` project / compute/zone

If either value is missing, IsoTTY should fail.

Where a project was last brought up is kept on the host in
`~/.isotty/projects/<hash>.gcp.yaml` and outlives `down`: the active
`gcloud` configuration is shared with other work and changes under it, and
a project should come back where it was without the human naming it again.
It is not in `.isotty/`, which is synced, so that the VM cannot point the
next `up` at another GCP project.

While the VM is up, `up` refuses a project or zone other than the VM's:
it would find no VM there and make a second one, leaving the first with no
state pointing at it. Moving takes a `down` first.

## VM Shape

Current defaults:

* Ubuntu LTS
* machine type: `e2-standard-4`
* boot disk size: `50GB`
* workspace path: `/workspace`

Project-local VM shape can be configured with:

```text
./.isotty/vm.yaml
```

Example:

```yaml
provider: gcp

gcp:
  machine_type: e2-standard-8
  boot_disk_size: 200GB
  image_family: ubuntu-2404-lts-amd64
  image_project: ubuntu-os-cloud
```

Or update it from the CLI:

```bash
isotty vm gcp show
isotty vm gcp set --machine-type e2-standard-8 --boot-disk-size 200GB
```

The boot disk follows the configuration on every `up`: one smaller than
`boot_disk_size` is grown, while the VM runs, and the root partition and
file system with it, so work that needs more room gets it without making
the VM again. The growth is recorded in the VM event log as
`disk-resize`. GCP cannot shrink a disk, so a disk larger than the
configuration is kept and `up` says so; `isotty down` and `isotty up` make
the VM again at the configured size. A disk costs by its size whether the
VM runs or not. The machine type, the image and the other settings take
effect only when the VM is made.

## Up

Every `up` brings the VM to the configuration, whether it created the VM or
not, so a VM whose first `up` failed, or one made before a package was added
to the configuration, still gets it. What is installed keeps its version:
checking costs far less than reinstalling on every `up`.

`~/.isotty/home` is copied over the VM home on every `up`, so personal files
such as `~/.claude/CLAUDE.md` are the same on every VM.

The post-install script runs on every `up`. Running it exactly once cannot be
promised when an `up` may stop anywhere; a script that must do something once
checks that for itself.

`up` first waits, up to 10 minutes, for what a stopped `up` left running in
the VM, since a step that finishes late can undo the new `up`'s work.
`isotty up --ignore-running` goes on without waiting.

That the steps reach the configuration is proved in [spec/](../spec/README.md).

### Time zone

`up` sets the VM's time zone to the host's, so that an agent tells the
time, and reads the times in a log, as the human does: a VM is made in
UTC, and an agent there reported every time in UTC to a human who reads
their own clock.

* The zone is the host's by its name, such as `Asia/Tokyo`: `TZ` when it
  names one, else what `/etc/localtime` links to. A name carries the
  zone's rules, summer time among them, where an offset would not.
* A host that does not tell its zone by name leaves the VM's as it is,
  and `up` says so, rather than guess one.
* It is set before the user is let in: a process keeps the zone it
  started in.

### What the user waits for

`up` lets the user into the VM once they can start an agent there, and does
the rest of its steps in the background, in a process that outlives the
terminal. `up --no-attach` lets nobody in, and does every step before it
returns.

* A step is there for an act: the user starting the agent, or something
  the agent then does, pushing to GitHub, reading mail, running the
  project's tools. Each act needs some of what the steps make and no
  more, so only what the first act needs keeps the user waiting. The acts
  and what each needs are in [spec/Spec/Acts.lean](../spec/Spec/Acts.lean).
* The user also waits for what isotty promises of a session from its
  start, whatever the agent does in it: its acts are recorded, its work is
  seen so that the VM does not stop under it, and it is told how the rest
  of the setup stands. And for what an agent starts when it starts and
  does not look for again, the MCP servers registered with it: one put in
  later is not there for that session.
* Which steps those are is not written by hand. Each step tells what it
  needs another to have made, Lean works out from the acts which steps
  the user waits for, and checks that the table marks exactly those, that
  they come first, and that no step is there for nothing. A step added
  without thought does not pass, which is the point: the list of steps
  grew to where nobody saw that most of them kept the user waiting for
  nothing.
* The agent learns how the rest stands as it learns of the sync: each
  prompt names what is not there yet, and `isotty-sync status` and
  `isotty-sync wait [name]` tell and wait. A command that is not in yet
  is simply not found; the prompt's line is what says to wait for it.
* A failure in the background is told to the agent, with the step and the
  error as they are, and the agent tells the human to run `up` again: the
  `up` that could have said so has left the terminal to the session. The
  error may name things of the host, a path, a project; the agent is who
  the human works with, not someone to keep them from.
* The steps reach the VM over one connection, a shell there that reads
  them in turn. A connection for each step cost a start of gcloud and an
  SSH handshake every time, most of an `up` that had nothing to install.
  It asks nothing of SSH but a remote shell, so it does not rest on
  connection sharing, which Windows' OpenSSH lacks.
* When the background's process cannot reach the VM any more, it cannot
  tell it of the failure either, and the setup reads as going on until
  the next `up`.

## Idle Stop

A VM with agents configured powers itself off once no agent has had work
for 30 minutes, so a VM the human walked away from stops costing compute
time. The VM decides, not the host: the case worth stopping is the one in
which the human closed the laptop, and then no host process is there to
decide. A guest power-off leaves the instance as `isotty stop` does, with
its disk; the next `up` starts it and makes the sync session again. What
`stop` flushes to the host first stays on the disk and syncs at that `up`.

Work is what the agents' own hooks report, which `up` installs:

* a session has work from a prompt until its turn ends, so a turn that
  waits for the human's approval is work
* after the turn, a Claude Code session still has work while it has
  background tasks or scheduled prompts (`/loop`, CronCreate) that will
  wake it, since stopping the VM would lose them
* a turn the human interrupted ends without Stop; Claude Code's idle prompt
  and Codex's Interrupt end its work
* a session whose agent process is gone has none

Codex runs a hook added to its settings only once the human has reviewed it
with `/hooks`, so until then its work is not seen, and the VM can power off
while it works. Claude Code takes the hooks up without that.

Neither an attached terminal nor typing into it counts: what costs is the
VM, and the agents' turns are what the human leaves it running for. The
machine-level signals other products use, connections, CPU or input, were
not taken: a connection left open keeps a VM up for nothing, and an agent
waiting on its model looks idle to the CPU. Each `up` counts as work, so a
VM does not power off right after one.

`isotty-idle check` runs every minute from a systemd timer and records the
power-off in the VM event log as `idle-stop` before it powers off.

An attach open at the power-off ends there, saying so, instead of attaching
again: before each attempt it asks GCP whether the VM still runs, since
attempts against a VM that is off only fail until the next `up`. The
attach-end event is not recorded then; the VM is off, and `idle-stop` is
already in its log. A power-off cuts ssh while GCP still reports the VM as
running, so a drop that finds it running waits 15 seconds and asks again
before the first attempt.

The time is the host's choice, never synced, since what the VM may cost is
the human's to decide:

```text
~/.isotty/idle.yaml
```

```yaml
stop_after: 2h       # 0 never stops
notice_before: 10m   # 0 tells the agents nothing
```

The next `up` takes a change to the VM.

Five minutes before the power-off, or `notice_before`, each session
without work is told that it is coming, with a prompt typed into its pane
as a wake's is: an agent whose work waits for the human can then leave
word of it, where it would otherwise stop without a sign.

* The notice comes within the time without work, not after it, so the VM
  stops when it did before.
* The turn that answers the notice is not work, nor is anything it leaves
  running: counted, it would put the power-off off each time it was
  announced. The VM powers off when it was going to, whether or not that
  turn has ended, so an agent that cannot leave its word, the host being
  away, does not keep the VM up.
* The first prompt a session gets after the notice is taken for the
  notice, not told by its text: what a hook is given of a prompt differs
  between the agents.
* A prompt after that one is work as any other, and calls the power-off
  off: a human who came back to answer is not to lose the VM under them.
* A session whose agent runs outside tmux is not told; there is no pane
  to type into.

## Local State

IsoTTY keeps local VM state under:

```text
~/.isotty
```

It is written early enough that `isotty down` can still clean up after a failed `up`.

The stored state includes:

* project path
* project hash
* GCP project
* zone
* instance name
* sync mode

## Security Posture

The VM backend assumes:

* no local home directory mount
* no SSH agent forwarding by default
* no service account attached to the VM and no access scopes, so nothing in
  the VM can obtain a Google credential from the metadata server
* no automatic credential copying from the host; logins made in the VM are
  kept per project, see [Agent design](AGENT.md)

This is a practical isolation layer, not a high-assurance sandbox.
