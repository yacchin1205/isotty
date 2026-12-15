---
name: isotty-appstore
description: Read App Store Connect for this project's apps with the isotty-appstore command: the versions on the App Store and their states, the "What's New" of a version in each language, the review of a version, and the processing and TestFlight state of an uploaded build. Use when preparing a release, writing release notes from the last ones, or checking whether an upload was processed or a version was submitted or approved.
---

# isotty-appstore

The human can name apps of their App Store Connect for this project. You
read them through the host, with the API key kept there. It is read only:
nothing here creates a version, attaches a build, saves a text or submits
for review; those are the human's, in App Store Connect.

```
isotty-appstore status                                    # the apps named for this VM
isotty-appstore versions [--platform ios|macos|tvos|visionos]
isotty-appstore version --platform ios                    # the version on the store now
isotty-appstore version 2026.12.15 --platform ios         # a version by its number
isotty-appstore build 2026.12.15 2026121501 --platform ios
```

Add `--app <bundle id>` when several apps are named, and `--json` for the
answer as JSON.

- `versions` lists platform, version, state and when it was created, the
  newest first.
- `version` gives the state, how it is released, the build attached, the
  last submission to App Review and the "What's New in This Version" of
  each language. Without a version it answers the one that is
  `READY_FOR_DISTRIBUTION`, which is the one on the store.
- `build` finds an upload by the version and build number it was
  uploaded with: whether App Store Connect has processed it
  (`PROCESSING`, `VALID`, `INVALID`, `FAILED`), where it stands in
  TestFlight for internal and external testers, the beta review, the
  beta groups it was added to, and the App Store version it is attached
  to. An upload just made may not be there for some minutes.

The states are App Store Connect's own words; report them as they are.

- An app that is not named is refused with the command the human runs on
  the host (`isotty host appstore add <bundle id>`); ask them.
- What the key on the host may not read, App Store Connect refuses, and
  the answer says so; tell the human, the key's role is theirs to choose.
- Do not edit `/workspace/.isotty/appstore.yaml`. It is synced to the
  host, and the host stops serving App Store Connect while it differs
  from what the human pinned; `isotty daemon status` there says why.
- Every read is recorded in the audit log the human reads.
