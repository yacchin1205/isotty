---
name: isotty-xcode
description: Build, test, archive and upload the project's iOS and macOS apps, and install them on the human's devices, with the isotty-xcode command, which runs the host's Xcode. Use whenever a task needs xcodebuild, a simulator, an XCUITest run, a device or TestFlight: this VM has no Xcode.
---

# isotty-xcode

This VM is Linux and has no Xcode. The host is a Mac that has it, with the
human's signing identities and their devices plugged in. `isotty-xcode`
asks the isotty daemon on the host to build the host's copy of this
workspace, after the sync has carried your edits over, with the host's
`xcodebuild`, within what is pinned in `/workspace/.isotty/xcode.yaml`.

```
isotty-xcode status
isotty-xcode build    --project <path> --scheme <scheme> --destination <destination> [--setting KEY=VALUE]...
isotty-xcode test     --project <path> --scheme <scheme> --destination <destination> [--only-testing <id>]... [--skip-testing <id>]...
                      [--test-plan <plan>] [--parallel-testing yes|no] [--uninstall <bundle id>]... [--xcconfig <path>] [--setting KEY=VALUE]...
isotty-xcode devices
isotty-xcode install  --project <path> --scheme <scheme> --device <udid> [--setting KEY=VALUE]...
isotty-xcode archive  --project <path> --scheme <scheme> --destination generic/platform=<platform> [--setting KEY=VALUE]...
isotty-xcode validate <archive-id>
isotty-xcode upload   <archive-id>
```

`--workspace <path>` takes the place of `--project`. A destination is
written as xcodebuild takes it: `platform=iOS Simulator,name=iPhone 16`,
`platform=macOS`, `platform=iOS,id=<udid>`, `generic/platform=iOS`.
`status` lists the simulators the host has and what the agreement allows.
`--xcconfig` takes a file under /workspace, for build, test, install and
archive. `--uninstall` takes the app off the test's simulator before the
test, so it starts from a first launch; it works on simulators only, and
leaves every other app there alone.

Ctrl-C, or ending the command, cancels the operation on the host too; an
upload runs to its end there.

When the project has its own test script, run what it runs: the same
destinations, `--only-testing`, `--parallel-testing` and `--xcconfig`,
and `--uninstall` where it takes the app off the simulator first.

## What comes back

- The log of every run is saved under `/tmp/isotty-xcode/` and its path
  printed; on the terminal you see the errors, warnings, test results and,
  when it fails, the last lines. Read the log file for the rest.
- `test` prints the result summary xcresulttool reads, failures with their
  messages, and saves the attachments, screenshots among them, under
  `/tmp/isotty-xcode/<run>/`. Look at the screenshots there.
- `archive` prints an archive id and the bundle ids and versions of the app
  and what it embeds. The archive stays on the host; `validate` exports it
  for App Store Connect on the host, which checks its signing and profiles,
  and `upload` sends it to App Store Connect. Versions are uploaded as
  archived; set `MARKETING_VERSION` and `CURRENT_PROJECT_VERSION` with
  `--setting` at archive time if they are to change.
- Built apps stay on the host. A simulator or macOS app is not handed to
  this VM; test it with `test`, and put it on a device with `install`.

## Before you run

- A request outside the agreement is refused before anything runs: an
  operation, a kind of destination, a device or a signing team that is not
  pinned. Ask the human to widen it with `isotty host xcode enable` on the
  host if the task needs it.
- Install, archive, validate, upload, and a build or test for a device
  or the Mac are recorded in the audit log.
- The build output stays in the relay's place on the host: build settings
  that say where the build writes (`SYMROOT`, `CONFIGURATION_BUILD_DIR`
  and the like) are refused.
- Follow the project's own rules for releases (version numbers, who
  approves an upload); the relay does not know them.
- One operation runs at a time per project; a second waits for the first.
- If the gateway is unreachable, the host is asleep or offline: keep your
  work, retry later, and tell the human.
