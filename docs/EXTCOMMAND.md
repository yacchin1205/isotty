# External Command Design

IsoTTY can let the agent in the VM run a command the human keeps on the
host and does not show the agent: a tool of the human's own, or one that
holds credentials. The agent learns the command's name and how to use it,
and gets what it prints; the command itself, its code, its configuration
and what it reads on the host stay there.

## Model

```text
agent in VM --isotty-extcommand-<name> args--> 127.0.0.1:61001/extcommand/<name> ==ssh -R==> host gateway in `isotty daemon` --> the registered command (host user)
              stdout, stderr, exit code <--
```

* The human registers a command on the host under a name, with the skill
  that tells the agent how to use it. The VM gets a command
  `isotty-extcommand-<name>` and the skill `isotty-extcommand-<name>`; the
  prefix keeps them apart from the commands and skills the VM has of its
  own, whatever name the human picks.
* The host runs the registered command line followed by the arguments the
  agent gives, as an argument vector with no shell between. The agent may
  pass any argument: what the command does with them is the concern of the
  human who registered it, as it is when the human runs it. IsoTTY does not
  narrow a command the human chose to hand over.
* It runs in the host's copy of the directory the agent ran it in, or the
  project's top when the agent was outside the workspace, so a command that
  reads or writes the project's files finds them. The relay waits for the
  sync before the run, so the command sees what the VM wrote, and after it,
  so what the command wrote is in the VM when the agent's command returns.
* Standard input, output and error are carried both ways while it runs,
  and the agent's command exits with the host command's code. A command
  that asks a question on its standard input gets its answer from the
  agent. It runs without a terminal: an agent drives a command through its
  input and output, and a full-screen program is not something it can use.
* On a Mac the run holds `caffeinate -i`, so a long run is not cut by the
  Mac sleeping for want of use; the human's settings are back when it ends.
  A closed lid still sleeps.
* When the agent's side goes away, by an interrupt or the VM stopping, the
  host stops the command and every process it started.

## Config

Host only, never synced:

```text
~/.isotty/projects/<project-hash>.extcommand.yaml
```

```bash
isotty host extcommand add <name> --skill <SKILL.md> -- <command> [arguments]
isotty host extcommand remove <name>
isotty host extcommand show
```

The commands are what the VM is not to see, so nothing of them is in
`.isotty/`, and there is nothing in the VM's reach to pin against.

`add` looks the command up on the host's `PATH` and keeps the path it
found, since the daemon that runs it does not have the `PATH` of the
human's shell. Registering a name again replaces it.

The skill is a file the human keeps on the host. `isotty up` reads it again
each time, so an edit reaches the VM at the next `up`. Its front matter
needs a `description:` line, which tells the agent when to use the command;
its `name:` is replaced with the VM's name, and IsoTTY adds a note at its
end on how the command runs from the VM, so the human writes about the tool
alone. It is the one thing about the command the VM sees besides its
output, and the human writes it knowing that.

A change to the commands is served once `isotty up` has run.

## Audit

The VM event log (`/var/log/isotty/events.jsonl`) records each run twice:
`extcommand-start` with the name, the agent's arguments and directory, and
`extcommand-end` with how long it took and its exit code or why it failed.
What the command printed is not recorded; the agent has it.

## Security Posture

* the command, its code and what it reads on the host never enter the VM;
  the VM has its name, its skill and its output
* the VM runs only the commands the human registered, with the arguments
  after the registered ones; what those reach is the human's choice
* the registrations live on the host only; the VM cannot add or change one
* the gateway binds to `127.0.0.1` on both ends and is up while the VM
  runs; `isotty stop` takes it down
