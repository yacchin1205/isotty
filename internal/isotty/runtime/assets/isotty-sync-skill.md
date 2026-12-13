---
name: isotty-sync
description: Tell whether this VM is ready, its setup done and /workspace synced from the host, and wait for it, with the isotty-sync command. Use when a prompt says the VM is still being set up or /workspace is not fully synced, when a command or a skill you expect is missing, or when files you expect in /workspace are.
---

# isotty-sync

`isotty up` lets the human in as soon as an agent can be started. Two
things may still be going on then:

- The setup. The commands and skills of what the project uses (GitHub,
  Gmail and the like), its packages and the rest are put in after you
  started. Until one is there, its command is not found and its skill is
  not listed.
- The sync. `/workspace` is synced from the human's machine, and may still
  be empty or incomplete: the files arrive all at once when the first sync
  is done.

```
isotty-sync status        # how the setup and the sync stand
isotty-sync wait          # returns once the setup and the first sync are done
isotty-sync wait gmail    # returns once that one thing of the setup is there
```

While either is not done, each prompt carries a line saying so, with the
names of what is not there yet. Do not conclude that a command, a skill or
a file is missing, and do not make one in its place, before the `wait` for
it has returned. `wait` keeps waiting while the host is asleep or offline,
or its isotty daemon is not running, and says so; if your command runner
times out, run it again.

If the setup failed, the prompt's line and `wait` say at which step and
with what error. You cannot mend it from here: tell the human to leave the
session and run `isotty up` again on the host.
