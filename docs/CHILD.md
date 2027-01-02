# Child VM Design

IsoTTY can let the agent in the VM create VMs next to it, within the size
the human agreed to, through a relay in the host gateway that uses the
host's gcloud login. A child is reachable over SSH from its parent only and
goes when the parent stops or goes down.

## Problem

Some work does not fit the project's VM: a test server that needs a public
hostname and HTTPS, or a job that needs more CPU or memory than the VM has.
The agent could create a VM only with a credential, and a credential in the
VM is what IsoTTY exists to avoid. A VM made by hand outside IsoTTY has no
agreement around it, no record, and nobody deletes it.

## Model

```text
agent in VM --isotty-child--> 127.0.0.1:61001/child ==ssh -R==> host gateway in `isotty daemon` --> gcloud (host login)
```

* The relay is one service of the host gateway, mounted under `/child`.
  It creates instances with the host's gcloud, as `isotty up` does for the
  parent: same project and zone, no service account, no scopes.
* A child is named after its parent, `<parent>-<name>`, carries the labels
  `isotty_parent` and `isotty_child`, and `isotty list` shows it as
  `child of <parent>`.
* The agreement is the shape, not the use: how many children at once, which
  machine types, how large a boot disk, which ports open to the world. What
  runs on a child is the agent's business, as a function is the agent's in
  the Apps Script relay. A request outside the agreement is refused before
  any credential is used.

### Reach

* SSH: the relay makes an ed25519 key pair per child, puts the public key
  in the child's metadata (`enable-oslogin=false`, so the key is honoured)
  and hands the private key to the parent, which keeps it under
  `~/.ssh/isotty-child/`. The host keeps no key.
* Firewall rules named after the child, on the parent's network and bound
  to the child's network tag: TCP 22 from the parent's internal IP is
  allowed (priority 800), the exposed ports from `0.0.0.0/0` are allowed
  (850), and everything else from everywhere is denied (900). The deny rule
  is what keeps a default network's own rules, `default-allow-ssh` and
  `default-allow-internal` among them, from reaching the child; they rank
  below it. Rules of a higher rank than 900, and hierarchical firewall
  policies, are the project's and win; a rule admitting SSH from an office
  range or from IAP at priority 100 admits it to the child too.
* The world: the child has an ephemeral external IP, needed for apt and
  for a certificate. Egress is not restricted, as for the parent.
* The rules are created before the instance and deleted after it; a
  create that fails removes them again, and `stop` and `down` remove the
  rules of any child whose instance is already gone.

## Config

Project config, synced with the rest of `.isotty/`:

```text
./.isotty/children.yaml
```

```yaml
vms:
  max: 2
  machine_types:
    - e2-standard-8
    - n2-highmem-4
  max_boot_disk_size: 200GB
  expose:
    - 80
    - 443
dok:
  max: 1
  plans:
    - h100-80gb
  max_time_limit: 30m
```

```bash
isotty host children add --machine-type e2-standard-8
isotty host children add --machine-type n2-highmem-4 --max 2 --boot-disk-size 200GB --expose 8080
isotty host children remove --machine-type n2-highmem-4 --expose 8080
isotty host children show
isotty host children clear
```

The setting is what the agent may have children of, and the human adds to
it as to the repositories or the directories the agent may use: `add`
names machine types a child VM may have, or plans a [DOK task](#dok-tasks)
may use, one kind at a call, and `remove` takes them away. A kind whose
last one is removed is gone, while the other stays.
The limits stand beside them: how many at once, how large a boot disk,
which ports open. The first machine types come with one child at a time,
a disk as large as the project's own VM has and the ports 80 and 443,
unless `add` says otherwise; a later `add` changes a limit it names and
leaves the others. `clear` ends the setting: the last thing in it does
not go by `remove`. A file from before the setting had a part for each
kind, with the fields of the child VMs at its top, is read as it is.

A child
starts from the image and disk size a VM without `vm.yaml` gets, unless the
request names others. The image is part of the ask, not of the agreement:
gcloud resolves `image_project` with the host's login, so any image the
human can read is allowed, their own project's included, and a premium
image carries its licence fee on top of the machine type.

### Pin

`.isotty/` is synced two-way with `/workspace`, so an agent in the VM could
rewrite `children.yaml` and widen it. `isotty host children add`
therefore also records the accepted agreement on the host:

```text
~/.isotty/projects/<project-hash>.children.yaml
```

`up` compares the synced file with the pin and refuses to continue when
they differ or when no pin exists. While the VM runs, the daemon does not
serve the relay when they differ, and `isotty daemon status` says so.

## VM Side

`isotty up` installs, on every run:

* `/usr/local/bin/isotty-child`, a Python client with `status`, `list`
  and `delete` for every child, `create`, `ssh`, `stop` and `start` for a
  child VM, and `run`, `logs` and `fetch` for a [DOK task](#dok-tasks);
  `create` keeps the key, `ssh` uses it
* the sshd keepalive the other gateway services rely on
* the `isotty-child` skill for each agent in `agent.yaml`

Nothing is synced to a child; the agent copies what it needs over SSH.

## Lifecycle

A child exists for the parent's run. `isotty stop` and `isotty down` delete
every child of the VM, by label, before touching the parent, whatever state
the parent is in, and `isotty up` remembers nothing about them: a child that
is wanted again is created again. A parent stopped by other means keeps its
children until the next `isotty stop` or `down`. The agent can delete one at
any time with `isotty-child delete`.

The agent can also stop and start a child through the relay. A stopped
child keeps its disk, its firewall rules and its key, counts against the
agreement's number of children, and is deleted with the others. Starting
gives it a new ephemeral external IP, which the relay answers with so the
agent can set its DNS records again. A child shut down from inside stays
stopped until `isotty-child start`: the VM has no other way to start it.

The relay itself is up while the VM runs and the host's daemon can reach
it; `isotty-child ssh` works whenever the child runs.

## Audit

Every create, start, stop and delete is recorded in the VM event log
(`/var/log/isotty/events.jsonl`) as `child-create`, `child-start`,
`child-stop` or `child-delete`, with the name, the instance, the shape
(machine type, disk, image), the ports opened and the external IP, and the
result; a refused request is recorded too. `stop` and `down` record the deletions they make while the parent can
still take the record, and `down` does so before it archives the log. A
create whose record fails answers with an error and the key is not handed
over; the child exists and `isotty-child delete` removes it. What runs on a
child is not recorded: it is inside the agreement, on a VM that goes with
the parent.

## DOK tasks

A child of another kind: one command in a container on a GPU of Sakura's
Koukaryoku DOK, for work the project's VM and its child VMs have no GPU
for. The relay is a service of its own in the gateway, `/dok`; the agent meets
both kinds in `isotty-child`, under names they share, and the human
agrees to both in the one setting.

```text
agent in VM --isotty-child--> 127.0.0.1:61001/dok ==ssh -R==> host gateway --> DOK's API (host's API key)
                                                                          --> object storage (host's key): the task's input
```

* The agreement is the part `dok` of `.isotty/children.yaml`: the plans a
  task may use, how many tasks may wait or run at once, and the longest
  time limit. `isotty host children add --dok-plan h100-80gb` adds a
  plan; the first comes with one task at a time and 30 minutes unless
  `--max` and `--time-limit` say otherwise. It is there for what a GPU
  costs: the image and the command are the agent's to choose.
* The host's own is `~/.isotty/dok.yaml`, which `isotty host children
  login --dok-bucket <bucket>` writes once the keys it asked for were
  seen to work: an API key of Sakura Cloud, which needs no more than the
  access level "resource view" with access to DOK, and a bucket of
  Sakura's object storage with the key of a permission that may read and
  write it.
* A task is not entered. DOK's SSH joins a session to an interactive
  shell with a terminal, whatever the client asks for: a command given to
  `ssh` is not run, no exit code comes back, what is sent is read as typed
  keys and echoed, and its public keys are the account's, not a task's.
  It is for a human, and the relay does not use it.
* What a task is handed goes by the bucket. DOK's API takes no file, and
  the environment of a task holds 8192 characters in all. The relay puts
  the packed directory into the bucket, and the task starts by fetching
  it, into a directory of its own where the command then starts, with a
  URL that is signed for it alone and good for a day, since the task may
  wait that long for a GPU. The input is at most 32 MiB, as it
  travels from the VM in one request; what is larger, the container
  fetches from where it is published.
* What a task leaves comes back by DOK's API: its standard output and
  error, and the artifact DOK makes of `$SAKURA_ARTIFACT_DIR`, also of a
  task that failed or was cancelled.
* Every task has a time limit, the agreement's longest when the agent
  gives none: DOK lets a task without one run for twenty days. DOK takes
  no limit under ten minutes.
* The tasks of a parent are the ones that carry its tag, and the name of
  each is another tag: DOK keeps them, the relay keeps nothing, and it
  touches no task without the parent's tag. A name that a task of the
  parent has, whatever its state, is not given to another, so a run asked
  again after an answer was lost finds the task and takes no second GPU.
* A task that waits or runs is cancelled, and every input of the parent
  removed, when the parent stops: by `isotty stop` and `isotty down`, and
  by the daemon when it sees the VM not running, which is how a VM that
  powered itself off for want of agent work is met. While the host cannot
  reach DOK a task goes on, to its time limit at the latest. The records
  of the tasks stay in DOK, with what they left.
* `isotty list` on the host shows the tasks made for a VM as its
  children, as it shows the child VMs: a task that waits or runs is what
  costs.
* `isotty-child delete` cancels a task, waits for DOK to tell it stopped,
  and removes its record and its input, as deleting a child VM leaves
  nothing of it; the record of the delete says how the task ended and how
  long it ran, which DOK then no longer tells; should DOK still tell it running
  after a minute, the answer names the task and does not say it stopped.
* Every run, delete and cancel is recorded in the VM event log as
  `dok-run`, `dok-delete` or `dok-cancel`, with the name, DOK's id of the
  task, the plan, the image and the time limit, and the result; a refused
  request too. A cancel made for a VM that is already off is in the
  daemon's log only.

Not there: an interactive session, a port open to the world, a budget
across tasks.

## Security Posture

* the host's API key of Sakura Cloud and the secret of the bucket's key
  never leave the host; a task is given the URL of its own input and
  nothing else. That URL is good for a day and names the ID of the
  bucket's key, as a signed URL does, so it is read by the container and
  by whoever sees the task in DOK's control panel
* a parent reaches its own tasks only: the relay asks DOK for the tasks
  with the parent's tag and holds what it answers against that tag, and
  the VM cannot name a tag
* the host's gcloud login never leaves the host; the child has no
  credential either
* a child's SSH is reachable from its parent only, as far as the project's
  own firewall rules rank below the child's; the relay's key exists on the
  parent and nowhere else, while a key the project's metadata carries for
  every instance is honoured too, within the same rules
* `enable-oslogin=false` in the instance metadata overrides the project's
  OS Login setting but not the organization policy
  `constraints/compute.requireOsLogin`; under it the child comes up and the
  parent's SSH is refused
* the first SSH to a child trusts its host key; it is filed under the
  instance name, so a later child at the same internal IP is told apart
* the ports the agreement allows are the only ones open to the world, and
  the only ones open at all besides SSH from the parent
* the agreement bounds the count and the shape, not the image
* children are found by label, so `stop` and `down` delete them even after
  `isotty host children clear`
