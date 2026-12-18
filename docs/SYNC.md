# Sync Design

IsoTTY sync exists to keep risky execution away from the local project directory.

## Core Model

The model is:

```text
local project -> synchronized workspace -> isolated environment
```

Not:

```text
local project -> direct mount -> isolated environment
```

## Engine

The first synchronization engine is Mutagen.

IsoTTY manages Mutagen from the local machine and treats the isolated environment as the remote endpoint.

## Local State

IsoTTY keeps its sync state under:

```text
~/.isotty
~/.isotty/mutagen
```

IsoTTY uses its own `MUTAGEN_DATA_DIRECTORY` instead of sharing the user's default Mutagen state.

## Session Model

Each project owns one stable sync session:

```text
isotty-<project-hash>
```

IsoTTY owns the lifecycle:

* `up` creates the session
* `down` terminates it

## Modes

Default:

* `two-way-safe`

Optional:

* `one-way-safe`

`two-way-safe` is the default because it avoids silent unsynchronized data loss while still preserving the normal local-edit / remote-run workflow.

## Workspace

The remote sync target is:

```text
/workspace
```

## What Stays on the Host

Not all of the project is synced. IsoTTY keeps these on the host by
default:

```text
/.isotty/audit/
.env
.env.*
.npmrc
.pypirc
*.pem
*.key
.ssh/
.aws/
.gcloud/
.azure/
.kube/
.docker/
node_modules/
.venv/
```

A name without a slash matches at any depth, a leading slash means the
project's own, and a trailing slash a directory with all that is under it.
The list is one list, whatever the reason an entry is on it: most are
names that usually hold secrets, which the host keeps and relays (see
[AGENT.md](AGENT.md)); `node_modules/` and `.venv/` are large and made
again in the VM for its own platform; `.isotty/audit/` holds the sealed
audit archives (see [AUDIT.md](AUDIT.md)), of which `up` hands the VM its
own copy of what it may read.

The list goes by names, so it is a starting point and not a judgement of
what a file holds: a `.env` may hold nothing but settings the project does
not run without. Two things follow from that.

### The agent is told

A file that is silently left out looks, in the VM, like a file the project
never had, and an agent that builds or deploys without it does so with the
wrong settings and no sign of it. So the VM is told what the project holds
that the sync kept on the host, by path, a directory by its name alone:
when the first sync is done the daemon lists it, by the rules the sync
session itself was made with, and writes it with the sync's state, `isotty-sync status` and `isotty-sync wait` show it, and the
first prompt of a conversation after that carries it once, for the agent
that never had to wait. The viewer says the same of such a file (see
[BROWSER.md](BROWSER.md)).

The VM learns the paths, not the contents. IsoTTY trusts the agent and
distrusts mistakes; hiding from the agent that a file exists made a
mistake likely and kept nothing from it that a name gives away.

### The human lets through

What reaches the VM is the human's to decide, as with everything else the
host gives it:

```text
isotty host sync add <pattern>...
isotty host sync remove <pattern>...
isotty host sync clear
isotty host sync show
```

`add` names what is let through in spite of the defaults, in their
notation: a path (`config/.env`), a name at any depth (`.env.production`),
a pattern (`'.env.*'`, with `*` and `?` matching within one name) or a
directory (`/node_modules/`). `show` lists the defaults, what is let
through and what the project holds now that is not synced. The next
`isotty up` makes the sync session with the new rules.

* The rules are kept on the host alone, under `~/.isotty/projects/`, and
  not in the synced `.isotty/`: nothing in the VM can widen them.
* Mutagen takes the defaults followed by each pattern let through with a
  leading `!`, where a later pattern overrides an earlier one. The host
  decides by the same rules what the viewer serves and what the VM is
  told; a test under the `mutagen` build tag holds the two to the same
  answer for every file of a sample tree.
* A directory that is kept is not looked into, so a pattern inside one
  would let nothing through, and `add` refuses it and names the directory
  to let through instead. What a directory let through holds is still
  subject to the defaults: `node_modules/x/.env` stays on the host.
* The rules hold in both directions: a file the agent creates in the VM
  under a kept name stays in the VM and goes with it.

## Security Posture

The sync design assumes:

* no direct bind mount of the local project by default
* no silent conflict resolution that can lose unsynchronized data
* no automatic syncing of common secret material, and none left out
  without the VM being told
