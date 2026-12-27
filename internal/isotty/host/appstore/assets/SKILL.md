---
name: isotty-appstore
description: Read App Store Connect for this project's apps with the isotty-appstore command: the versions on the App Store and their states, the "What's New" of a version in each language, the review of a version, the processing and TestFlight state of an uploaded build, the history of submissions to App Review and what was told App Review for a version. Use when preparing a release, writing release notes from the last ones, checking whether an upload was processed or a version was submitted or approved, or learning from earlier submissions what to prepare for the next.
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
isotty-appstore reviews [--platform ios] [--limit 20]     # the submissions to App Review
isotty-appstore review-notes 2026.10.7 --platform ios     # what the human told App Review for a version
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

- `reviews` lists the submissions to App Review, the newest first: the
  state, when it was submitted, and what it held, an app version, an
  in-app event, a custom product page and so on, with how each item
  fared. It tells how earlier releases went: what was submitted
  together, what was rejected and submitted again. A submission that is
  `COMPLETE` was approved or was withdrawn; its items tell which. The
  only date is that of the submission.
- `review-notes` gives what the human told App Review for a version: the
  notes, whether a demo account was required and given, whether a
  contact was given, and the names of the attachments. Read those of a
  version that was approved to see what to prepare for the next one. The
  notes are filtered, as the header of `isotty-appstore --help` says; who
  to call and how to sign in are never told, only that they were given.
  Unless `isotty-appstore status` says `review: none` beside the app,
  the first read answers that the human is asked: tell them to run
  `isotty review` on the host, then read again, which waits for their
  decision.

What App Review wrote, a rejection's reason or its messages, is not in
App Store Connect's API and cannot be read here; ask the human for it, a
screenshot of the App Review page will do.

The states are App Store Connect's own words; report them as they are.

- An app that is not named is refused with the command the human runs on
  the host (`isotty host appstore add <bundle id>`); ask them.
- What the key on the host may not read, App Store Connect refuses, and
  the answer says so; tell the human, the key's role is theirs to choose.
- Do not edit `/workspace/.isotty/appstore.yaml`. It is synced to the
  host, and the host stops serving App Store Connect while it differs
  from what the human pinned; `isotty daemon status` there says why.
- Every read is recorded in the audit log the human reads.
