# Xcode Design

IsoTTY can let the agent in the VM build, test, archive and upload the
project's iOS and macOS apps, and install them on the human's devices,
with the host's Xcode, through a relay in the host gateway. The VM is
Linux and has no Xcode; the host is a Mac that has it, with the human's
signing identities and the devices plugged into it.

## Problem

An Apple platform app is built with Xcode, which runs on macOS only. An
agent in the Linux VM can write the code but cannot build it, run its
tests or its simulator, sign it, put it on a device or send it to
TestFlight. A macOS VM would be a second place to keep the project, the
signing identities and the Apple account, on hardware Apple's licence
limits to two such VMs per Mac, and it reaches no device the human plugs
into the Mac.

## Model

```text
agent in VM --isotty-xcode--> 127.0.0.1:61001/xcode ==ssh -R==> host gateway in `isotty daemon` --> xcodebuild, xcrun (host user)
                 logs, results, screenshots, the built product <--
```

* The relay is one service of the host gateway, mounted under `/xcode`.
* It builds the host's copy of the project, the one the sync keeps,
  after the sync has carried the VM's writes to the host. Nothing of the
  source travels through the relay.
* It runs `xcodebuild` and `xcrun` as the host user, so the human's Xcode,
  its accounts, the signing identities in the login keychain and the
  devices paired with the Mac are what count. Nothing about them is
  configured in IsoTTY.
* What it runs is fixed: each operation is one `xcodebuild` or `xcrun`
  command line the relay writes, with the project, scheme, destination and
  build settings the request names. The VM names no command and no flag.
* The agreement is what may happen on the host: which operations, which
  kinds of destination, which devices, which teams sign. What the project
  holds, its targets and their build phases, is the agent's business, as
  the code that runs on a child VM is: the agent is trusted, and a mistake
  is kept to what was agreed and shows in the record.

## Operations

| operation | on the host | answers |
|---|---|---|
| status | none | the agreement, the Xcode version, the simulators |
| build | `xcodebuild build` | the log, the products' paths |
| test | `xcodebuild test`, `xcrun xcresulttool` | a summary, the failures, the attachments (screenshots) |
| devices | `xcrun devicectl list devices` | the devices the agreement names, and whether they are there |
| install | `xcodebuild build` for the device, `xcrun devicectl device install app` | the log |
| archive | `xcodebuild archive` | an archive id |
| validate | `xcodebuild -exportArchive` with a validation destination | the validation result, the signing, bundle ids, versions and entitlements of the archive and what it embeds |
| upload | `xcodebuild -exportArchive` with `destination=upload` | what App Store Connect answered |

`test` and `install` include `build`; `upload` includes `archive` and
`validate`. A request names the project or workspace by its path in the
workspace, the scheme, the destination, and build settings as `KEY=VALUE`;
the relay refuses a path outside the project.

The VM cannot read an `.xcresult` bundle: it is a database for Xcode's
tools. The relay reads it on the host and answers with the summary, each
failure with its message and place, and the attachments, screenshots
among them, as files. The bundle itself stays on the host.

An archive holds the signed app; it stays on the host, and the VM knows it
by its id. `validate` and `upload` take that id. An archive goes with the
project's other build output, described under Lifecycle.

Missing on purpose:

* Running the app on a device under the debugger. `devicectl` installs and
  launches; attaching LLDB from the VM is not offered.
* Choosing how versions are numbered, or asking anyone before an upload.
  Those are the project's rules, which the agent working on it follows;
  the relay asks only whether the agreement allows the operation.
* Managing signing: creating certificates, profiles or App IDs. Automatic
  signing in the host's Xcode does what it does for the human.

## What the host keeps

The build output is kept apart from the project, under
`~/.isotty/xcode/<project-hash>/`: DerivedData, result bundles and
archives. Building into the project's own `build/` or DerivedData beside
it would put them in the sync, which carries them to the VM and back.

Simulators are the host's: the relay boots the one a destination names
and leaves it booted, as Xcode does. One operation runs at a time per
project, since they share DerivedData.

## Config

Project config, synced with the rest of `.isotty/`:

```text
./.isotty/xcode.yaml
```

```yaml
allow:
  - build
  - test
  - install
  - archive
  - upload
destinations:
  - simulator
  - macos
  - device
devices:
  - 00008110-001234560E12801E
teams:
  - ABCDE12345
```

```bash
isotty host xcode enable --allow build --allow test --destination simulator --destination macos
isotty host xcode enable --allow build --allow test --allow install --allow archive --allow upload \
  --destination simulator --destination macos --destination device \
  --device 00008110-001234560E12801E --team ABCDE12345
isotty host xcode show
isotty host xcode disable
```

`enable` writes the whole agreement; running it again replaces it.
`--device` takes a device's identifier as `xcrun devicectl list devices`
shows it; `show` lists the devices paired with the Mac to choose from.
`--team` names the development teams the products may be signed for; a
request whose `DEVELOPMENT_TEAM`, or whose project's, is another is
refused. `destination device`, `archive` and `upload` need a team.

The accepted agreement is also kept on the host, in
`~/.isotty/projects/<project-hash>.xcode.yaml`; `up` refuses to continue
when the synced file differs from it, and the daemon does not serve the
relay then, as described for GitHub in [GITHUB.md](GITHUB.md#pin).

The relay is served only on a Mac with Xcode; `enable` elsewhere is
refused and says why.

## Audit

Every install, archive, validate and upload is recorded in the VM event
log as `xcode-<operation>`, with the project, scheme, destination or
device, the build settings named, and for an archive its id, bundle ids
and versions; an upload also with what App Store Connect answered. Builds
and tests are not recorded: they change nothing outside the host's build
output.

## VM Side

`isotty up` installs, on every run:

* `/usr/local/bin/isotty-xcode`:

  ```
  isotty-xcode status
  isotty-xcode build    --project <path> --scheme <scheme> --destination <destination> [--setting KEY=VALUE]...
  isotty-xcode test     --project <path> --scheme <scheme> --destination <destination> [--only-testing <id>]... [--setting KEY=VALUE]...
  isotty-xcode devices
  isotty-xcode install  --project <path> --scheme <scheme> --device <id> [--setting KEY=VALUE]...
  isotty-xcode archive  --project <path> --scheme <scheme> --destination <destination> [--setting KEY=VALUE]...
  isotty-xcode validate <archive-id>
  isotty-xcode upload   <archive-id>
  ```

  `--workspace <path>` takes the place of `--project`. A test's
  attachments are written under `/tmp/isotty-xcode/` and their paths
  printed.
* the `isotty-xcode` skill for each agent in `agent.yaml`

## Lifecycle

The relay is up while the VM runs and the host's daemon can reach it. An
operation while the host is away fails within seconds with an error that
says so; one the host goes away from mid-way fails, and its build output
stays on the host for the next. A build can take minutes; the request
waits for it.

The build output goes with `isotty down`.

## Security Posture

* the relay runs only `xcodebuild` and `xcrun`, with command lines it
  writes; the VM names the project, scheme, destination and build
  settings, not commands or flags
* a build runs what the project's targets hold, build phases and package
  plugins included, as the host user, as it does when the human builds;
  Xcode's own trust prompts for package plugins and macros still apply
* only the operations, kinds of destination, devices and teams of the
  agreement are served
* signing identities, the Apple account, archives and result bundles stay
  on the host, and so do the built products; the VM receives logs,
  summaries and attachments
* installs, archives, validations and uploads are recorded in the VM event
  log
