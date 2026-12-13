---
name: isotty
description: Tell the human what to do on their host when the work needs something this VM does not have, such as access to a service or a repository, a package, a port opened, a bigger VM or another time before it stops. Use when a task needs something only the host can give, and whenever the human asks how to do something with isotty.
---

# isotty

This VM was made by isotty, which the human runs on their own machine, the
host. What the VM may reach and what it holds is set up there, by the
human, with the `isotty` command. You cannot run it: it is not in this VM,
and what it decides is the human's to decide.

Two files tell how it is used, both of the very isotty that set this VM
up:

- `__ISOTTY_README__` is isotty's README: what each thing is for and how
  the human sets it up, thing by thing.
- `__ISOTTY_USAGE__` lists every command with its arguments.

When the work needs something from the host, or the human asks how to do
something with isotty:

1. Find it in the README. If it is not there, look for a command that
   fits in the usage.
2. Tell the human the command to run, and where: on the host, in the
   project's directory unless the README says otherwise. Give it as the
   README or the usage writes it, with the human's own values in place.
   Do not make a command up; say so when you find none.
3. Say what the README says comes after, for the change to reach this
   VM.

The README speaks to the human: "you" there is them, and "inside the VM"
is you. A command's own help, on the host, tells its options.

This skill names no command of its own, and neither should you from
memory: the two files are what is true of this isotty.

Why isotty works as it does is not in this VM. The design notes are in
the `docs` directory of https://github.com/yacchin1205/isotty, for a human
who wants the reasons.
