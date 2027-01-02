# opeco Design

IsoTTY installs [opeco](https://github.com/yacchin1205/opeco-link) in the VM
by default whenever an agent is configured, so the agent can keep the person
informed on their phone or desktop while the host may be asleep.

## Why in the VM

The agent runs in the VM and keeps running when the person closes their
laptop. Notifications must therefore leave from the VM: opeco runs there and
talks to opeco.link directly. The host is needed only once, to pair a device.

## Pairing through the host

opeco shows a one-shot QR code on a loopback page of the machine it runs on
and opens it with the command named by `BROWSER`. In the VM there is no
browser, so the [host daemon](FORWARD.md#the-host-daemon) carries both the
page and the "open it" request to the host, through `isotty-open`:

```text
VM:   opeco mcp --qr-port <port>, BROWSER=/usr/local/bin/isotty-open
        page on 127.0.0.1:<port>; session_create runs
        isotty-open http://127.0.0.1:<port>/qr/<token>
          --POST /open--> 127.0.0.1:61001 ==ssh -R==> host gateway
host: gateway runs the desktop opener; the browser reaches the page through
      ssh -L 127.0.0.1:<port>:127.0.0.1:<port> (held by the daemon)
```

The page is reached on the host at the address opeco serves it on in the VM,
so the URL opens unchanged and opeco reports `qr_opened: true` because
`isotty-open` succeeded. When the host cannot be reached, `isotty-open` fails,
opeco reports `qr_open_error`, and the agent shows the URL instead. After
pairing the host plays no part.

The QR forward appears as `opeco-qr` beside the project's own forwards and,
like them, is up while the VM runs.

opeco needs no configuration: it is installed whenever
`.isotty/agent.yaml` lists an agent, unless it is turned off.

## Pairing without being asked

An agent with opeco pairs when the person asks it to. In the VM that is too
late a habit: the person hands over work and leaves, and pairing takes them
scanning a code. So as each request arrives while the agent has no opeco
session, a hook tells it to pair before it starts, unless the request is
only a quick question, and not to ask again once the person has declined.
Once a session runs, the hook says nothing of it.

The hook is IsoTTY's, on the `UserPromptSubmit` event of each agent, and
calls opeco's hook tool with the words as `without_session`: only the opeco
process knows whether a session is running, while pushing to pair is a
choice of this environment that opeco does not make for its other users.
Codex asks the person to review a new hook with `/hooks` before it runs.

The reminder comes and goes with opeco: there is no switch for it alone.

## Turning it off

For one project:

```bash
isotty host opeco disable
isotty host opeco enable
isotty host opeco show
```

`disable` writes `enabled: false` to `.isotty/opeco.yaml` and `enable`
removes that file. For every project of a host user, the same line goes in
`~/.isotty/opeco.yaml`, which is never synced.

Either file turns opeco off, and neither turns it on over the other. The
project's file is synced into the VM, where the agent can rewrite it; were
it able to overrule the host user's, the VM could bring back the QR forward
and the opener a human had refused. All the VM can do with its file is turn
its own opeco off.

The setting takes effect at the next `isotty up`. With opeco off, `up`
removes it from the VM instead of installing it: the binary, the MCP server
and the hooks in each agent's settings, and the skill. It does so on every
`up`, since an agent's saved state carries the registration into the next
VM. The daemon then holds no QR forward.

## Whose card it is

An agent names its session after its work and renames it as the work
changes, so the title alone does not tell the human, who follows several
projects on one device, which project a card is. `up` therefore sets
opeco's own `title_prefix` in the VM's `~/.opeco/config.json` to the name
of the project's directory: opeco puts it in front of whatever title an
agent gives. It is opeco that does so and not a request to the agent,
which an agent may not keep.

## Keeping the session

An agent started anew, after an [idle stop](VM.md#idle-stop) or by a wake,
would otherwise start with no session and ask for another pairing, since
each agent's opeco keeps its session in its process. So `up` gives the VM
one session for all its agents, through opeco's own `session_dir` in
`~/.opeco/config.json`, kept in `/var/lib/isotty/opeco`: on the VM's disk,
outside the synced workspace and the agents' saved homes, so it lives and
dies with the VM.

That puts the session's keys on the VM's disk. A human who would rather
keep them in the agents' processes turns it off for every project in the
never-synced `~/.isotty/opeco.yaml`, or for one in the project's
`.isotty/opeco.yaml`:

```yaml
persist: false
```

As with `enabled`, either file turns it off and neither turns it back on
over the other; an agent that rewrites the project's file can only keep
the keys off the disk. Turning it off closes the session and removes what
keeping it installed.

The session tells the paired devices how the VM stands:

* a status as the VM starts, from a systemd unit
* a notification as it stops by itself, having had no work: a status
  would take the place of the agent's last one, which says where its work
  stood. `isotty stop` sends none: the human who ran it knows
* `isotty down` closes it, since the VM that holds its keys goes

These are also what keeps the session from expiring, a day after
its last use: a VM started daily keeps it. One that cannot be sent, the
session having expired among the reasons, goes into the VM event log as
`opeco-status` or `opeco-notify` and holds up neither the start nor the
stop.

The agents share the session and one cursor of responses, so a response
goes to the first agent that reads it.

## Word for an agent without work

An agent learns of a response as it sends something or as a prompt
arrives. One that ended its turn does neither, so what the human writes
from their phone then would wait until they came back to the session. The
[idle check](VM.md#idle-stop), which runs every minute and knows which
sessions have no work, asks opeco how many responses wait unread, and when
no session has work it types a prompt into the one that last had some: to
read them and act on them.

* The prompt names no response. `opeco pending` counts without reading, so
  the agent reads the response itself and it is handed over once, to the
  one that acts on it; and what a person wrote is not typed into a pane.
* A session is told once of the same responses: an agent that left them
  unread is not asked again until another arrives.
* Any response counts, a dismissed notification too. Being told of
  something that needed no act costs a turn; not being told is what this
  is for.
* The turn is work, so the VM stays up for it. Once the VM has powered
  off nothing watches: its card says so, and the human starts it.

## When no terminal is attached

What an agent writes in its session is read by the human in the terminal
`isotty attach` opened. With none attached, after a wake or when the human
closed theirs and follows from the phone, it is read by no one: a result
stays unseen, and a turn that asks in the terminal waits for an answer
that does not come. The agents' hooks, the ones the
[idle check](VM.md#idle-stop) learns of a session's work by, tell the
agent so, as long as the session is paired with opeco and so has a way to
reach the human:

* A turn that ends goes on once, with word that the human does not see
  what was written and that opeco reaches them. The agent judges whether
  anything of it needs them; the turn after that ends as any does.
* An approval the agent waits for is told to the human as a notification
  that names the tool and what it was asked to do. Nothing is decided for
  them: the dialog stays in the terminal until they attach.
* A question the agent would ask in a dialog of the terminal is refused,
  with word to ask it through opeco, as a request with the choices.

Whether a terminal is attached is asked of tmux, which the agents run in
and `attach` connects to: any client of its server counts, since a second
terminal attaches to a session of its own that shows the same windows. It
is not read from the SSH connections to the VM: the sync, the gateway and
the forwards hold theirs while no one looks. An agent started outside
tmux runs in a terminal of its own, and is left alone.

## The QR port

opeco learns its QR port when the agent starts, and the host must use the same
number, so the port is fixed per project for the life of its VM. `up` picks
the lowest port from 61002 (above the Linux ephemeral range) that no other
project on this host holds and keeps it in the project state
(`~/.isotty/projects/<hash>.json`, which `down` removes); the daemon reads
it from there. Two projects held by one host's daemon therefore never share
the port.

## What `up` installs

On every `isotty up`, unless opeco is turned off:

* the latest opeco release from GitHub Releases, verified against its
  `checksums.txt`, as `/usr/local/bin/opeco`
* `/usr/local/bin/isotty-open`, which posts a URL to the host gateway
* for Claude: `opeco-link` in `~/.claude.json` as an MCP server running
  `opeco --qr-port <port> mcp` with `BROWSER=/usr/local/bin/isotty-open`,
  opeco's agent hooks and the pairing reminder merged into
  `~/.claude/settings.json`, and opeco's skill under `~/.claude/skills/`
* for Codex: the same server and environment as the `[mcp_servers.opeco-link]`
  table of `~/.codex/config.toml`, opeco's hooks and the pairing reminder
  merged into `~/.codex/hooks.json`, and opeco's skill under
  `~/.codex/skills/`

opeco's hooks and the skill are fetched from the opeco repository at the
same release, so opeco stays the only place that defines them.

IsoTTY follows opeco's latest release rather than pinning one: opeco is a
client of the opeco.link service and its apps, and the latest release is the
one opeco keeps compatible with them. What IsoTTY requires of the CLI is
expressed as a minimum version in `internal/isotty/opeco/setup.go`; `up`
fails when the latest release is older than that.

## Security Posture

* opeco's session keys live in the VM process, like everything else the
  agent does there; the host never holds them
* the QR page binds to the VM loopback and is reachable from the host only
  through the daemon's forward
* the VM can make the host browser show only URLs under the forwarded QR
  port; any other URL is refused by the gateway, and every accepted request
  is audited
* what that port serves is under the VM's control: the gateway cannot tell
  opeco's page from anything else bound to it, so the host browser renders
  VM-controlled content when it opens the page. Such a page has whatever the
  browser can reach, including services on the host's loopback that trust
  any local client (a local ep_weave accepts WebSocket connections from any
  origin, for instance). Opening it is the VM acting through the human's
  browser; the audit record of the request is what says it happened
* treat an unused pairing QR code or URL as a temporary secret, as
  [opeco's security notes](https://github.com/yacchin1205/opeco-link#security-notes)
  describe
