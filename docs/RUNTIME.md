# Runtime Design

What the VM installs beyond its image is a set of lists in `.isotty/`, one
per installer. The human edits them with `isotty runtime` on the host, the
agent with `isotty-runtime` in the VM, and every `up` installs what they
list.

## User Story

```bash
isotty runtime apt add ripgrep jq
isotty runtime npm enable --node 22
isotty runtime npm add firebase-tools@15
isotty runtime pip enable --python 3.12
isotty runtime pip add 'pypdf==4.*'
isotty runtime container add docker
isotty runtime agent add claude
```

In the VM, the agent:

```bash
isotty-runtime pip add pdfplumber
isotty-runtime show
```

## Contract

* `apt`, `npm`, `pip`, `container` and `agent` each take `add`, `remove`,
  `clear` and `show`; the lists are `apt.txt`, `npm.txt`, `pip.txt`,
  `container.txt` and `agent.yaml`
* `npm enable --node <major>` writes `node.txt`, and `pip enable --python
  <version>` writes `python.txt`; the version is required, and `add` refuses
  until it is there. `disable` deletes the version and the list: a list
  without the runtime it runs on would be refused by `up`
* an entry is what its installer takes as one argument, a version in it
  included (`firebase-tools@15`, `pypdf==4.*`); an entry that starts with
  `-` or holds a space is refused, so no entry becomes an option of the
  installer
* `up` installs what is missing and leaves what is installed at its
  version, as for apt; an entry that names a version is how a version is
  kept. What is removed from a list stays in the VM until `down`
* `container` installs Docker, the one engine there is, and adds the login
  user to its group
* Node.js comes from NodeSource at the major version of `node.txt`; the
  agents' CLIs need it, so with an agent and no `node.txt` it is installed at
  isotty's default major
* npm's global prefix is `/opt/isotty/npm`, owned by the VM's user, and its
  `bin` is on the PATH of login shells, through `/etc/profile.d`: the attach,
  tmux and a wake's resumed agent start one. What `npm install -g` puts
  there, by `up`, the agent or a human, is found alike, so no command of it
  is linked elsewhere; the agents update themselves there without sudo
* `pip enable` installs uv, the Python of the version with it, and a
  virtual environment at `/opt/isotty/python`; `python`, `python3`, `pip`
  and `pip3` in `/usr/local/bin` run it. They are scripts that exec the
  environment's commands, not links to them, since a Python started through
  a link outside the environment does not find it. Ubuntu's
  `/usr/bin/python3` is left as it is, for the system's own tools
* `isotty-runtime <installer> add` in the VM installs at once, with the
  same scripts `up` runs, and appends to the list only when the install
  succeeded; `enable` likewise. The lists sync to the host with the
  workspace

## Why the agent records without approval

The lists are files of the project, and what the agent writes to them shows
in the project's diff, as its other changes do. An install the agent can
already do by hand in the VM is not a new power; recording it only makes the
next VM like this one. A review would ask the human about something the
agent could do anyway, and isotty is not a cage.

## Why there are no bundles

isotty used to offer named bundles of tools. A bundle grows into a box of
whatever was once useful, and with the agent able to install and record
what a task needs, a bundle chosen by name in advance saves the human
nothing. The Firebase CLI is an npm package like any other.

## Why there is no lock

A list records what the project needs, not the exact versions a VM got.
The installers already read version ranges; a project that needs one
version names it in the entry.
