# Agent Design

IsoTTY can install coding agent CLIs during `up`.

## Config

Project-local agent configuration lives in:

```text
./.isotty/agent.yaml
```

Example:

```yaml
agents:
  codex: {}
  claude: {}
```

Node.js version is configured separately:

```text
./.isotty/node.txt
```

Example:

```text
22
```

`node.txt` must contain only a Node.js major version.

`node.txt` exists because Node.js is a general runtime, not just an implementation detail of one agent.

## First Agents

The first supported agents are:

* `codex`
* `claude`

## Install Timing

Agent installation happens during `isotty up`.

IsoTTY prepares the required Node.js runtime first, then installs the configured agent CLIs in the VM.
Node.js is installed through the NodeSource apt repository.

## Updates

The agents update themselves, as they do on any machine: Claude Code and
Codex install their new version with npm's global install when they start
or run. `up` installs them once and leaves their version to them.

So the CLIs are the VM user's to write. npm's global prefix in the VM is
`/opt/isotty/npm`, owned by that user, and `up` installs them there as
that user (see [Runtime design](RUNTIME.md)). npm's own global prefix is
root's, which the agents cannot write, and an update there fails. The user can install
as root anyway with sudo, so this gives the agents nothing they could not
already do; it only lets their updaters do it.

The CLIs are outside the home. `down` saves the agents' homes and the next
`up` restores them, which would bring an old CLI back with them.

A version change is not tied to `up`. An agent picks up a new version on
its next start, a wake's resumed conversation among them, which is how its
users run it elsewhere too.

A VM whose agents an earlier `up` installed as root is moved over on its
next `up`: that copy is uninstalled and the agents are installed again
under the user's prefix, so one copy of each is left.

## Resume

`isotty up --resume` opens the terminal on the agent's last conversation,
so coming back to the VM is one command whether the VM ran on, was stopped
or was made again.

- When a conversation of the agent still runs, its tmux window is the one
  the terminal opens on, the one that ran last when there are several.
  Nothing new is started: a second agent on the same conversation would
  write it from two places. A conversation a wake resumed is found the same
  way.
- Otherwise the agent resumes its most recent conversation in the
  workspace in a new window, with its own way to do so (`claude
  --continue`, `codex resume --last`), and starts a new one when there is
  none. Which conversations ran is known to isotty only while the VM's disk
  lasts, but the conversations themselves are in the agents' homes, which
  `down` saves and `up` restores, so the agent is the one that knows them.

`isotty up --prompt "<prompt>"` does the same and gives that conversation the
prompt, with or without `--resume` beside it, so the agent is at work while
the human gets there: an `up` takes minutes on a VM that was off, and the
human would otherwise wait for it only to type.

- The agent that is resumed is started with the prompt. One that runs and
  has no work has it typed into its pane, as a wake's is.
- One that works, or waits for an approval, is not given it, and `up` says
  so: keys typed then would cut into the work or answer the approval in
  the human's place.
- It is given once the agent can be started, not when all of `up` is
  done: the agent is told what is not there yet, as in any session.

Before `up --resume` starts an agent, it waits for the gateway to answer in
the VM. An agent reaches for it at its start, for an MCP server the host
serves, and one it does not find then is gone for that session; the daemon
has the project by then, but its tunnel takes a moment to stand. After a
minute `up` goes on with a warning, so that a host that serves nothing does
not keep the human out.

It takes exactly one configured agent: with two, which one the human meant
is a guess. It needs the tmux attach, since a plain shell has no window to
open on, and an attach, so not `--no-attach`. These are refused before `up`
starts.

## Notifications

An agent that finishes or waits for an answer rings the terminal bell. The
bell character is the one signal that passes ssh and tmux to whatever
terminal the human attached from, where it shows as a badge on the tab, a
bounce or a sound, as that terminal is set. Left to itself each agent
rings nothing in a VM: Claude Code's automatic choice asks the terminal
program, which ssh does not forward, and on Apple Terminal reads the
host's profile, which the VM cannot; Codex rings only while the terminal
is unfocused, which it learns from focus events that tmux does not forward
and Apple Terminal never sends. So `up` sets, for Claude,
`preferredNotifChannel` to `terminal_bell` in `~/.claude/settings.json`,
and for Codex, `notification_method` to `bel` and `notification_condition`
to `always` under `[tui]` in `~/.codex/config.toml`. A key that is already
set is left as it is, so a human who wants another channel sets it once in
the VM and the saved state carries it on.

## Credentials

IsoTTY never copies credentials from the host into the VM. Authentication
happens inside the isolated environment, once per project.

A login made in the VM would die with the VM, so `isotty down` saves each
configured agent's home state and `isotty up` puts back each saved path the
VM does not have:

| agent | saved paths |
|---|---|
| `claude` | `~/.claude`, `~/.claude.json` |
| `codex` | `~/.codex` |

A path the VM has is the VM's own and is left as it is. A path is put
together beside the home, on its file system, and moved into place in one
rename, so it is there whole or not at all, and an `up` that stopped during
the restore restores it on the next one. Every saved agent's state is
restored, whether the project configures the agent now or not, so that
whether a path is the saved one does not depend on what the configuration
was when something else first wrote into it.

The agent's state at `down` is the state the next VM starts with, including
logins, settings, and the agent's own record of trusting `/workspace`; only
the agent's temporary files and caches are left out. The settings IsoTTY
itself writes into those files are merged again on every `up`, after the
restore. Codex's `config.toml` is read and written as data, so a comment in
it does not live past an `up`.

The state is stored with the project as `.isotty/<agent>.tar.gz.enc`,
encrypted with AES-256-GCM under `~/.isotty/agents.key` (mode 600, created on
first use). It moves and dies with the project, and `ls .isotty` shows it.
Without the key it is ciphertext, so committing or syncing it exposes nothing;
the key never leaves the host. `.isotty/` is synced into the VM, so the VM
sees the archive too: it cannot read or forge it (a modified archive fails to
decrypt), but it can delete it, after which the next `up` asks for a login.

`down` fails when the state cannot be saved, so a login is not lost
silently; `down --force` removes the VM anyway. A VM that has no agent
state at all, because its `up` failed before the restore, leaves the saved
state as it is. Removing an agent with
`isotty runtime agent remove` deletes its saved state.

## Guide

An agent whose work needs something from the host, access to a service,
a package, a bigger VM, can tell the human what to run there. Every `up`
gives the VM the README and the usage text of the isotty that ran it,
under `/usr/local/share/isotty`, and each agent a skill, `isotty`, that
says how to read them.

* The agent is given what the human reads, not an account written for
  it: one of its own would be a second telling of how isotty is used, to
  keep true beside the README, and they would come apart.
* The usage text comes from the command itself. The README tells how a
  thing is set up and does not name every command; the usage does.
* The skill names no command, and a test keeps it so: what goes wrong in
  an agent's advice is mended in the README, where a human finds it too.
* The design notes under `docs` are not given. They tell why, and their
  examples of commands are there for the reasons; given to the agent,
  they would become a third account of how isotty is used. The skill
  points a human who wants the reasons to the repository.
* The files are of the isotty that set the VM up, so what the agent
  tells fits the commands the human has.
