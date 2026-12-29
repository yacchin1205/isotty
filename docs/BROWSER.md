# Host Browser Design

IsoTTY can let the agent in the VM operate a web application the human is
logged in to, with Playwright, in a browser window on the host that holds
the login. The human names the sites.

## Problem

An agent that is to show how a web application is used, in a video for a
report say, has to use it as someone logged in. A login of the human's in
the VM is what IsoTTY exists to avoid: the VM is where packages are
installed and scripts run, and what is in it can leave it. An account made
for the purpose, or a stand-in for the site that logs in, costs work each
time and shows something other than the real thing. The human recording by
hand does it again at every change, and not the same way twice.

The relays IsoTTY has reach a service through its API with a credential
the host keeps. A web application that has only its pages has no such way
in; the way in is a browser the human logged in with.

## Model

```text
agent in VM: Playwright --connectOverCDP--> 127.0.0.1:61001/browser ==ssh -R==> host gateway in `isotty daemon` --> a Chrome window of its own (host user)
```

```bash
isotty host browser add https://review.example.dev
isotty host browser remove https://review.example.dev
isotty host browser clear
isotty host browser show
isotty up
```

* The human names the origins the agent may operate, as they name the
  repositories or the labels of the other relays. The names are pinned on
  the host and synced in `.isotty/browser.yaml`.
* The window is opened when the agent first connects, empty: a Chrome
  with a profile of its own, made then and removed when the window
  closes. The origins are a set with no first among them, so the agent
  goes to the one its work is at. The human logs in there, and the agent,
  who cannot, tells them that the window waits. It is not the human's everyday browser: it has none of
  its tabs and none of its logins, so nothing done in it reaches them.
* The agent drives the window with Playwright, as it would a browser of
  its own. The relay passes Chrome's DevTools protocol between the two,
  and speaks it to Chrome over a pipe, not a port: a port on the loopback
  would let any process on the host, and a page in a browser there, drive
  the window.
* On macOS, Chrome is started as responsible for itself. macOS holds
  the program that started another responsible for what it does: Chrome's
  own writes to its bundle were refused as isotty's, with a notice to the
  human that isotty tried to change an application, and a page's request
  for the camera would have been shown as isotty's. `posix_spawn` can
  disclaim that, which a fork cannot, so the relay calls it in the system
  library, which a Go binary for macOS is linked against with or without
  cgo.
* The window closes when the human closes it, when the origins change,
  and with the gateway, that is when the VM stops. The profile
  goes with it, and the login. There is no time limit: the human named
  the origins for a piece of work and is the one to say when it is over.
* One window for a project, and one connection to it at a time. A
  script's `browser.close()` ends its connection and leaves the window,
  so the next script finds it as it was, logged in.
* `isotty-browser status` in the VM tells the origins, where to connect
  and whether the window is open.

## Why Playwright itself

The agent knows Playwright, and the skill has only to say where to
connect. A set of operations of IsoTTY's own would be one more thing to
learn, less than what Playwright does, and named differently.

Playwright runs scripts in the page to find and press things, so the
agent can read what a page's script can. That is inside the agreement.
IsoTTY trusts the agent and distrusts mistakes: within the origins the
agent acts as the human who logged in, and the relay is there for the
mistakes, not to make a misuse impossible.

## What the relay holds back

Two mistakes are likely enough to stop, and each is refused with its
reason:

* **Leaving the origins.** A move of the tab out of the origins that
  follows something the agent did, a `goto`, a link pressed, a script, is
  failed before the request leaves the host. The tab then shows Chrome's
  error page, and the agent goes on with a `goto` back; one sent while
  the error page is still loading is interrupted and has to be sent
  again. While the tab is outside the origins, what the agent sends to
  act there, input and navigation, is refused.

  The agent's acts are what it sends as input, a navigation, a reload or
  a new tab, and a move within five seconds of one is taken to follow
  it: a press that leads elsewhere does so at once, and a human on their
  way through a login takes longer to reach the next page. The scripts
  Playwright runs in a page are not counted. It runs them all the time,
  for every wait, and a human's move would be held with them.
* **Taking the login along.** Reading the browser's cookies wholesale is
  refused. Playwright's `storageState()` does that, and saving it to a
  file is what a script written from habit does to keep a login: the file
  would be the login, in the VM.

A login often passes through another site, as a GitHub login does. The
human does that part: the window is theirs to use at any time, and a move
they make is not held back. The agent goes on once the tab is back within
the origins.

## The agreement

`isotty host browser add` says what the human agrees to:

* Within the origins, the agent acts as the human who logged in. IsoTTY
  does not know what a page's buttons do, so what the human can press
  there, the agent can.
* What the window shows, pictures, recordings and the pages' text, goes to
  the VM as the agent takes it, without the filter and without a review.
  Naming the origins is the human's judgement of what may be seen. This
  differs from the Gmail and Redmine relays on purpose: a picture is not
  text the filter reads, and an agent that operates a page sees it.

## Audit

The VM event log records the use of the window so that it reads as what
it is: the human let the agent use a browser they logged in to.

| event | holds |
|---|---|
| `browser-open` | the origins the window was opened for |
| `browser-navigate` | where the tab went, without its query, marked `agent` when it followed the agent's act; one that is not is the human's, or the page's own |
| `browser-input` | a click and where, a key, the text the agent typed |
| `browser-capture` | a picture or a recording's frames handed to the VM: size and digest |
| `browser-refused` | a move out of the origins, an act outside them, a read of the cookies |
| `browser-close` | how it ended: the human closed it, the origins changed, the connection to the VM ended |

* The pictures are not kept in the record. What the agent took is in the
  VM, and the digest ties a file there to its event.
* The scripts Playwright runs in a page are its own machinery, many for
  one click, and are not recorded one by one. The clicks, keys and moves
  they lead to are.
* Of the human, the record holds where the tab went. The query of a URL,
  where a login's codes travel, is left out, and what they type is not
  read.

## Security Posture

* the login is in a browser profile on the host, and reading the cookies
  wholesale through the relay is refused
* the window has nothing of the human's everyday browser
* the agent operates within the origins the human named, and a move out
  of them that it caused does not leave the host
* within the origins the agent acts as the human and sees what they see:
  that is the agreement, stated when the origins are named
* the window's opening and closing, the moves, the agent's input, its
  captures and every refusal are recorded
