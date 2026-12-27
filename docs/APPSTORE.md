# App Store Connect Design

The agent in the VM reads App Store Connect for the apps the human named,
through a relay in the host gateway, read only, with the API key kept on
the host.

## Purpose

Preparing a release, the agent needs what App Store Connect knows: what
the last version on the store said was new, in each language, and where
the upload it just made stands, processed or not, attached to a version
or not, in review or not. That is behind an account the VM does not
have. [Xcode](XCODE.md) uploads with the account in the human's Xcode
and asks App Store Connect nothing afterwards.

## Model

```text
agent in VM --isotty-appstore--> 127.0.0.1:61001/appstore ==ssh -R==> host gateway in `isotty daemon` --> api.appstoreconnect.apple.com
                  the fields named below <--
```

* The relay is one service of the host gateway, mounted under
  `/appstore`.
* The key is an App Store Connect API key, kept on the host in a
  profile, which is the name it goes by: `default` when none is given.
  `isotty host appstore enable` takes the key's `.p8` file and its id,
  and asks App Store Connect for the apps to see that it takes the key. Neither the key nor a token reaches a
  VM. A key file inside the project is refused, since the project is
  synced into the VM. `disable` takes a profile's key off the host.
* A project names the profile it reads with and its apps, by bundle id,
  with `isotty host appstore add`, in `.isotty/appstore.yaml`, pinned on
  the host as the other relays' files are. `add` looks the app up with
  the profile's key, so that an app the key does not see is refused
  there.

## Operations

| operation | asks App Store Connect for | answers |
|---|---|---|
| status | nothing | the apps named |
| versions | `GET /v1/apps/{id}/appStoreVersions` | platform, version, state, release type, dates, the newest first |
| version | the same with a filter, `.../appStoreVersionLocalizations`, `.../build`, `GET /v1/reviewSubmissions` | the version, its "What's New" in each language, the build attached, its last submission to App Review |
| build | `GET /v1/builds` with the app, version, build number and platform, including its beta detail, beta review, beta groups and App Store version | processing, expiry, the TestFlight states, the beta review, the names of the beta groups, the App Store version it is attached to |

| reviews | `GET /v1/reviewSubmissions` for the app, and each one's `.../items` | the submissions to App Review, the newest first: state, date, and what each held with how it fared |
| review-notes | `.../appStoreVersions/{id}/appStoreReviewDetail` with its attachments | what was told App Review for a version: the notes, whether a demo account and a contact were given, the attachments' names |

`version` without a version answers the one whose state is
`READY_FOR_DISTRIBUTION`, the one on the store. `reviews` reads the items
of the newest twenty submissions unless asked for more, each being a
request of its own, and says how many there are.

## Decisions

* The relay does not pass App Store Connect's API through. A version, a
  build or a submission is addressed there by an id, not under its app,
  so a path does not tell whose it is, and the key reads more than the
  pinned apps. The relay asks the questions itself, starting from the pinned
  app, and answers the fields it names.
* It is read only. Creating a version, attaching a build, saving a text
  and submitting for review carry the human's authority towards Apple
  and stay with them.
* Each request goes with a token of its own, signed for five minutes,
  whose `scope` names that one `GET`. App Store Connect refuses a token
  for any request its scope does not name, so a mistake in the relay
  cannot write, whatever role the key has.
* `enable` puts a key in and `add` names what a project may read with
  it. The key is the host's and serves every project that names its
  profile; the apps are each project's.
* Keys go by profile names of the host's own choosing, as the AWS CLI's
  do, not by their ids: a human with one key names nothing, and one with
  the keys of several teams says which by a name they chose. One
  project reads with one profile.
* The key is an individual API key, which reads what its user may: the
  user's role, and the apps an Admin limited them to. A team key is not
  taken. It reads every app of the team whatever its role, and what it
  can do that an individual key cannot, provisioning, sales and finance
  reports and notarization, the relay does not read. App Store Connect
  has no read-only role, and Apple does not publish which role may read
  what through the API: what the key may not read, App Store Connect
  refuses, and the VM is told so in its words.
* People are not read: not the testers of a beta group, nor who
  submitted a version. The names of the beta groups are.
* The store texts and the states are not filtered or reviewed, unlike
  Redmine's, Gmail's and the host's directories' answers: the human wrote
  them for the public or Apple set them.
* What was told App Review is filtered and reviewed as those are (see
  [REVIEW.md](REVIEW.md)): it is written for Apple alone, and holds who
  to call and how to sign in. The contact and the demo account are told
  only as given or not, whatever the filter would make of them, and the
  demo account's password is not asked of App Store Connect at all. The
  notes and the attachments' names go through the filter, and the answer
  waits for the human's review unless the app was named with
  `--approve`, which is of that app alone. An attachment's content is not read.
* What App Review wrote is not read: App Store Connect's API has neither
  the reason of a rejection nor the messages, which the human reads on
  its App Review page. A submission has one date, when it was made, and
  `COMPLETE` is the state of an approved one and of a withdrawn one; the
  items' states tell which.
* A request is checked, its app against the pin and its platform,
  version and build number by their form, before anything is asked of
  App Store Connect.

## Audit

Every read that was answered is recorded in the VM event log as
`appstore-read`, with the app and what was asked of it; for what was told
App Review, also with what the VM received, where the filter changed it
and whether the human reviewed it, and as `appstore-withheld` when they
kept it back. A read that cannot be recorded is not handed over. See
[AUDIT.md](AUDIT.md).

## Security Posture

* the key stays on the host; the VM receives the fields above
* only the pinned apps are served; the file is synced from the VM, and
  the relay stops while it differs from the host's pin
* the relay sends only `GET` requests, each with a token scoped to it
* an answer from App Store Connect that names a next page elsewhere than
  the request's own path is refused, so the token goes nowhere else
