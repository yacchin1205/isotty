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
                 logs, test summaries, screenshots <--
```

* The relay is one service of the host gateway, mounted under `/xcode`.
* It builds the host's copy of the project, the one the sync keeps,
  after the sync has carried the VM's writes to the host. Nothing of the
  source travels through the relay.
* It runs `xcodebuild` and `xcrun` as the host user, `plutil` to read
  what an archive holds, and `caffeinate`, described under Lifecycle, so the human's Xcode,
  its accounts, the signing identities in the login keychain and the
  devices paired with the Mac are what count. Nothing about them is
  configured in IsoTTY.
* What it runs is fixed: each operation is the `xcodebuild` and `xcrun`
  command lines the relay writes, with the project, scheme, destination and
  build settings the request names. The VM names no command and no flag.
  A build that signs, for the Mac or a device, and an archive, are run
  with `-allowProvisioningUpdates`, so Xcode's automatic signing fetches
  the profiles it needs as it does when the human builds in Xcode.
* The agreement is what may happen on the host: which operations, which
  kinds of destination, which devices, which teams sign. What the project
  holds, its targets and their build phases, is the agent's business, as
  the code that runs on a child VM is: the agent is trusted, and a mistake
  is kept to what was agreed and shows in the record.

## Operations

| operation | on the host | answers |
|---|---|---|
| status | none | the agreement, the Xcode version, the simulators |
| build | `xcodebuild build` | the log |
| test | `xcodebuild test`, `xcrun xcresulttool` | a summary, the failures, the attachments (screenshots) |
| devices | `xcrun devicectl list devices` | the devices the agreement names, and whether they are there |
| install | `xcodebuild build` for the device, `xcrun devicectl device install app` with the scheme's app | the log |
| archive | `xcodebuild archive` | an archive id |
| validate | `xcodebuild -exportArchive` for App Store Connect, to a directory on the host | the log, the bundle ids and versions |
| upload | `xcodebuild -exportArchive` for App Store Connect with `destination=upload` | the log, with what App Store Connect answered |

`test` and `install` include `build`, `archive` includes `validate`, and
`upload` includes `archive`.

The log is streamed as xcodebuild writes it: a build takes minutes, and
the log is what the agent reads when it fails. The VM's client keeps it
whole in a file and prints the errors, warnings and test results.

`validate` is an export for App Store Connect without the upload:
xcodebuild re-signs the archive for distribution, with the profiles Xcode
has or fetches, and fails where Organizer's distribution would. Organizer's
own "Validate App", which asks App Store Connect, has no command line that
works with the account in Xcode; `upload` goes through App Store
Connect's checks, and fails with what they say.

An archive is exported with its versions as archived
(`manageAppVersionAndBuildNumber` false): the bundles the archive answer
listed, and the audit log recorded, are the ones uploaded. A version to
change is set as a build setting when archiving. A request names the project or workspace by its path in the
workspace, the scheme, the destination, and build settings as `KEY=VALUE`;
the relay refuses a path outside the project.

A test takes what xcodebuild's test action takes and a project's own test
script passes: tests to run or leave out, a test plan, whether to run in
parallel, and an `.xcconfig` (which build and archive take too). A UI test
often wants a first launch, and a script takes the app off the simulator
for that; `--uninstall <bundle id>` does it before the test, on the
simulator the destination names, as xcodebuild picks it. Only the apps
named go, and only from a simulator: the host's simulators serve the
human's other projects too, so erasing one is not offered, and a device or
the Mac is the human's own.

An `.xcconfig` is a file of the project, as the project file is: settings
it holds, those that say where the build writes among them, are the
project's own, described under What the host keeps.

The VM cannot read an `.xcresult` bundle: it is a database for Xcode's
tools. The relay reads it on the host and answers with the summary, each
failure with its message and place, and the attachments, screenshots
among them, as files. The bundle itself stays on the host.

An archive holds the signed app; it stays on the host, and the VM knows it
by its id. `validate` and `upload` take that id, and check the team the
archive was signed for against the agreement as it is then: an archive
made before a team was taken out of it is not exported for that team. An
archive goes with the project's other build output, described under
Lifecycle.

A signed build, for the Mac or a device, and an archive are checked for
their team before they run: the relay asks `xcodebuild -showBuildSettings`
which `DEVELOPMENT_TEAM` each target resolves to with the request's build
settings, and refuses a team the agreement does not name. A build for a
simulator does not sign for a team and is not checked. An archive is
built for a generic destination of a kind the agreement names:
`generic/platform=iOS` needs `device`, `generic/platform=macOS` needs
`macos`.

The check reads the team setting, which is what automatic signing signs
for. It does not follow a build that picks its identity by hand: an empty
`DEVELOPMENT_TEAM` with manual signing and a `CODE_SIGN_IDENTITY` of
another team in the keychain signs a Mac app for that team. Following
every way a build can choose an identity would mean reading the signing
the way Xcode does; the check is there for the mistake of building with
the wrong team, which shows in the team setting.

Missing on purpose:

* Running the app on a device under the debugger, or launching it there.
  `install` puts it on the device; attaching LLDB from the VM is not
  offered.
* Handing the built app to the VM. It is built for macOS or iOS and of no
  use in a Linux VM; it is tested with `test` and put on a device with
  `install`.
* Choosing how versions are numbered, or asking anyone before an upload.
  Those are the project's rules, which the agent working on it follows;
  the relay asks only whether the agreement allows the operation.
* Managing signing: creating certificates, profiles or App IDs. Automatic
  signing in the host's Xcode does what it does for the human.

## What the host keeps

The build output is kept apart from the project, under the OS's temporary
directory (`$TMPDIR`, else `/tmp`), in `isotty-<uid>/xcode/<project-hash>/`
as the [Docker relay](DOCKER.md) keeps its blobs: DerivedData, result
bundles, their attachments, archives and exports. The directory is
entered by its owner only, and one of that name that someone else made is
refused.

It is gigabytes, and none of it is the human's to keep: DerivedData is
built again, a result has been handed to the VM, and an archive is the
way from `archive` to `upload`. So it is kept where the OS clears what is
left, not in `~/.isotty`, which holds what the human set. An archive the OS
cleared before its upload is archived again. Building into the project's own `build/` or DerivedData beside
it would put them in the sync, which carries them to the VM and back. So a
request may not set the build settings that say where the build writes
(`SYMROOT`, `OBJROOT`, `CONFIGURATION_BUILD_DIR`, `DSTROOT` and the like);
`install` also takes the app from where those settings say it was built.
A project file that sets them itself, or that refers to files outside the
project, is the project's own, as its build phases are.

What a project has built stays until `isotty down` or until the OS clears
it: test results, their attachments, archives and exports are not pruned
before.

Simulators are the host's: the relay boots the one a destination names
and leaves it booted, as Xcode does. One operation runs at a time per
project, since they share DerivedData, also across the daemon reading the
project's config again.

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
`--device` takes a device's UDID, which xcodebuild and devicectl both
take; `show` lists the devices paired with the Mac to choose from, with
their UDIDs. devicectl lists the simulators among its devices; they are
left out, as a simulator is a destination of its own kind. `--team` names the development teams the products may be
signed for. `install` needs the device destination and a device;
`destination device`, `archive` and `upload` need a team.

The accepted agreement is also kept on the host, in
`~/.isotty/projects/<project-hash>.xcode.yaml`; `up` refuses to continue
when the synced file differs from it, and the daemon does not serve the
relay then, as described for GitHub in [GITHUB.md](GITHUB.md#pin).

The relay is served only where `xcodebuild`, `xcrun`, `plutil` and
`caffeinate` are
found, which is a Mac with Xcode; `enable` elsewhere is refused and says
why, and a daemon on a host without them leaves the relay out and says so
in `isotty daemon status`.

## Audit

Every install, archive, validate and upload, and every build and test
that signs, for a device or the Mac, is recorded in the VM event log as
`xcode-<operation>`, with the project, scheme, destination or
device, the build settings named, for an archive its id, bundle ids and
versions, and how it ended: done, failed with the error, or refused. The
record is made before the VM is told the answer. A signed build is
recorded because it reaches past the host: a test on a device installs on
it, and `-allowProvisioningUpdates` lets Xcode create profiles and register
devices in the human's Apple account. A build or test for a simulator
changes nothing outside the host's build output and is not recorded.

An upload runs to its end once started, also when the VM stops waiting
for it: cut short, App Store Connect may have it all the same, and the
record would say it failed.

## VM Side

`isotty up` installs, on every run:

* `/usr/local/bin/isotty-xcode`:

  ```
  isotty-xcode status
  isotty-xcode build    --project <path> --scheme <scheme> --destination <destination> [--setting KEY=VALUE]...
  isotty-xcode test     --project <path> --scheme <scheme> --destination <destination> [--only-testing <id>]... [--skip-testing <id>]...
                        [--test-plan <plan>] [--parallel-testing yes|no] [--uninstall <bundle id>]... [--setting KEY=VALUE]...
  isotty-xcode devices
  isotty-xcode install  --project <path> --scheme <scheme> --device <id> [--setting KEY=VALUE]...
  isotty-xcode archive  --project <path> --scheme <scheme> --destination <destination> [--setting KEY=VALUE]...
  isotty-xcode validate <archive-id>
  isotty-xcode upload   <archive-id>
  ```

  `--workspace <path>` takes the place of `--project`; a relative path is
  taken from the current directory. `--xcconfig <path>`, a file under the
  workspace, is taken by build, test, install and archive. The log of each run, and a test's
  attachments, are written under `/tmp/isotty-xcode/` and their paths
  printed.
* the `isotty-xcode` skill for each agent in `agent.yaml`

## Lifecycle

The relay is up while the VM runs and the host's daemon can reach it. An
operation while the host is away fails within seconds with an error that
says so; one the host goes away from mid-way fails, and its build output
stays on the host for the next. A build can take minutes; the request
waits for it.

A build or test takes minutes, a UI test run tens of them, and the Mac
going to sleep for want of use cuts it. So each command the relay runs is
accompanied by `caffeinate -i` bound to it: the Mac stays awake while it
runs, and the human's own settings are back as soon as it ends. Keeping
the Mac awake any longer, or with the lid closed, is the human's call on
their machine; a closed lid still sleeps.

When the VM stops waiting, the host going to sleep or offline in between,
the relay stops what it was running, the command and what it started:
each runs in a process group of its own, which is stopped as a whole, as
xcodebuild leaves test runners and compilers behind it. An upload is the
exception, described under Audit. The VM's client says the host went away
and where the log so far is kept; the operation is run again. Stopping the
client, with Ctrl-C or by ending its process, is how an operation is
cancelled: the host sees the VM stop waiting, and an upload still runs to
its end.

The build output goes with `isotty down`.

## Security Posture

* the relay runs only `xcodebuild`, `xcrun`, `plutil` and `caffeinate`, with command
  lines it writes; the VM names the project, scheme, destination and build
  settings, not commands or flags
* a build runs what the project's targets hold, build phases and package
  plugins included, as the host user, as it does when the human builds;
  Xcode's own trust prompts for package plugins and macros still apply
* only the operations, kinds of destination, devices and teams of the
  agreement are served; the project or workspace must be under the host's
  copy of the project, and a symlink out of it is refused
* signing identities, the Apple account, archives and result bundles stay
  on the host, and so do the built products; the VM receives logs,
  summaries and attachments
* installs, archives, validations, uploads and signed builds are recorded
  in the VM event log
