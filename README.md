# IsoTTY

<p align="center"><img src="docs/logo.png" width="280" alt="A crab waving from a tide pool"></p>

IsoTTY is a disposable isolated development sandbox.

The name is *iso*lated + *tty*, but it reads just as well as 磯 (iso), the rocky shore: a tide pool is a little sea of its own, cut off from the ocean until the next tide, and so is each VM.

It creates an isolated environment for a project, syncs files into `/workspace`, and lets you attach and work there instead of running risky tasks on your local machine.

## Concept

Developer machines tend to hold credentials, tokens, and private source trees.
IsoTTY keeps risky tasks such as package installs, setup scripts, and agent execution inside a disposable isolated environment instead of running them directly on the local machine.
The goal is to preserve a normal terminal workflow while moving execution across a safer boundary.

IsoTTY trusts the agent and distrusts mistakes: it is not a cage for a hostile agent, but a way to agree with the human on what the agent may reach, keep a mistake inside that agreement, and show afterwards what happened.

<p align="center"><img src="docs/overview.svg" width="720" alt="The project is synced into a disposable VM, where the agent and tools run; the host keeps credentials and services and relays only what the human pinned"></p>

## Requirements

* `gcloud`
* `mutagen`
* authenticated `gcloud` access to a GCP project

## Install

On macOS, with Homebrew:

```bash
brew install --cask yacchin1205/tap/isotty
```

`brew upgrade --cask yacchin1205/tap/isotty` takes a later release. The release binaries are not signed, and the cask clears macOS's quarantine on the one it installs.

Otherwise, download a release binary from GitHub Releases and place it somewhere on your `PATH`:

* https://github.com/yacchin1205/isotty/releases

For example:

```bash
curl -LO https://github.com/yacchin1205/isotty/releases/download/v2026.5.0/isotty_2026.5.0_darwin_arm64
mv isotty_2026.5.0_darwin_arm64 /usr/local/bin/isotty
chmod +x /usr/local/bin/isotty
```

## Quick Start

Set the GCP zone if needed:

```bash
export ISOTTY_GCP_ZONE=us-central1-f
```

The project and zone are remembered for the project, so a later `up`, after
`down` too, uses them without the variables.

Create an environment for the current project:

```bash
isotty up
```

Inside the VM:

```bash
pwd
# /workspace
```

`up` lets you in as soon as an agent can be started. The rest, the commands and skills of what the project uses, its packages and the sync, goes on in the background; the agent is told what is not there yet and waits for what it needs. If that part fails, the agent says so, and you run `isotty up` again.

Prepare the environment without attaching:

```bash
isotty up --no-attach
```

Attach later when you are ready to work in the VM:

```bash
isotty attach
```

The shell runs in a tmux session named `isotty`, so detaching (`C-b d`) or losing the connection leaves the agents running, and the next `isotty attach` returns to them. `tmux: false` in `~/.isotty/attach.yaml` gives a plain shell instead. Any number of terminals can attach at once.

Come back to the agent where it was:

```bash
isotty up --resume
```

`isotty up --prompt "look at the CI of the open pull request"` does the same and gives that conversation the prompt, whether the agent still runs, as after an `up` for a changed setting, or is resumed, so it is at work by the time you are in; one that is in the middle of work is left alone.

With one agent configured, the terminal opens on its last conversation: on its window when the agent still runs, else resumed in a new one, or a new conversation when there is none. See [Agent design](docs/AGENT.md#resume).

The port forwards and the services the host offers the agent, ep_weave, GitHub and the others below, are held by `isotty daemon`, one per host user, which `up` starts (on a Mac as a launchd agent). They are up while the VM runs, attached or not, as long as the host is awake and online; `isotty stop` takes them down. `isotty daemon status` shows how each project is held and what went wrong last, and the daemon logs to `~/.isotty/daemon.log`. See [Forward design](docs/FORWARD.md#the-host-daemon).

Stop the VM for the night and keep everything else:

```bash
isotty stop
```

The VM stays on its disk with the workspace, the installed tools and the agents' sessions, but it no longer costs compute time. Running processes, a tmux session say, end as on a reboot. The next `isotty up` starts it again.

A VM with agents does this by itself once no agent has had work for 30 minutes; `stop_after` in `~/.isotty/idle.yaml` on the host changes the time, and `0` turns it off. Five minutes before, the agents are told, so that one whose work waits for you can leave word of it; `notice_before` changes that time. See [VM design](docs/VM.md#idle-stop).

An agent can stop and be woken later in the same conversation, with the VM off in between: it asks with `isotty-wake in 1h "<prompt>"`, and the host starts the VM and resumes the conversation at that time, or at each time of a cron schedule with `isotty-wake every "0 6 * * *" "<prompt>"`. Allow it per project, on the host:

```bash
isotty schedule enable    # the host's daemon starts the VM for the wakes
isotty schedule show      # whether this project allows it, and its wakes
isotty schedule status    # each wake's next time and its last try, of every project
isotty schedule disable
```

A wake needs your logins on the host: gcloud to start the VM, and `aws login` where the project's agents act on AWS. When one is expected to end before a wake, the daemon shows a notification on a Mac twelve hours before the wake, and `isotty schedule status` says it under the wake. A login does not tell when it ends, so you say how long one lasts in `~/.isotty/login.yaml` on the host, `gcloud: 24h` and `aws: 12h` unless you do; `0` is a login that does not end.

See [Wake design](docs/WAKE.md).

Destroy the environment:

```bash
isotty down
```

`down` saves the configured agents' login state from the VM into `.isotty/`, encrypted with a key kept under `~/.isotty`, so the next `isotty up` of the same project starts logged in. See [Agent design](docs/AGENT.md).
It also archives the VM's audit log into `.isotty/audit/`, sealed the same way; the next `up` unpacks the records into the VM for the agent to read, and `isotty audit logs --archive <file>` reads one on the host. See [Audit design](docs/AUDIT.md).

## Common Commands

```bash
isotty status
isotty list                               # every isotty VM, with the project it belongs to, and the children of each
isotty daemon status                      # what the host serves each project, and what went wrong
isotty audit logs
isotty audit logs -f
isotty audit archive                      # keep the VM's audit log with the project, sealed
isotty audit logs --archive .isotty/audit/<time>.tar.gz.enc
isotty --debug up
```

## Project Config

`isotty up` brings the VM to what these files say on every run, a VM it creates and a VM that exists alike: what is missing is installed, and what is installed keeps its version; the agents update themselves (see [Agent design](docs/AGENT.md#updates)). What is removed from them stays in the VM until `down`. An `up` that stopped part way leaves nothing the next `up` does not finish; it first waits for what the stopped one left running in the VM, up to 10 minutes, and `isotty up --ignore-running` goes on without waiting. See [VM design](docs/VM.md#up).

Packages:

What the VM installs with apt, npm and pip, and its container engine, are lists in `.isotty/`, one entry a line. You edit them on the host, and the agent records what it installs in the VM with `isotty-runtime`, so the next `up` installs it again; both show in the project's diff.

```bash
isotty runtime apt add ripgrep jq                 # .isotty/apt.txt
isotty runtime npm enable --node 22               # .isotty/node.txt: Node.js from NodeSource
isotty runtime npm add firebase-tools@15          # .isotty/npm.txt: npm install -g
isotty runtime pip enable --python 3.12           # .isotty/python.txt: the environment python3 and pip run
isotty runtime pip add 'pypdf==4.*' pdfplumber    # .isotty/pip.txt
isotty runtime container add docker               # .isotty/container.txt
isotty runtime npm show
```

Each takes `add`, `remove`, `clear` and `show`; npm and pip are enabled first with the version they run on, and `disable` forgets their list too. An entry may name a version, as its installer reads it. See [Runtime design](docs/RUNTIME.md).

Port forwards:

These forwards are up while the VM runs, so services running in the VM are reachable on local `localhost` ports.

```bash
isotty host forward add web --local-port 8080 --remote-port 8080
isotty host forward list
```

Stored in:

```text
./.isotty/forward.yaml
```

The agent can ask for a forward itself when it has something for you to open, with `isotty-forward request <port>` in the VM. The request waits for you in `isotty review`: approve it with `a` and give the port on your host, or press Enter for a free one, or decline it with `r`. An approved forward is written to `forward.yaml` and held at once, without `up`; `isotty host forward remove` takes it away. See [Forward design](docs/FORWARD.md#requests-from-the-agent).

ep_weave notes:

The agent in the VM can read and write pads in the [ep_weave](https://github.com/NII-cloud-operation/ep_weave) running on the host, through a gateway that the host's daemon provides.
Run ep_weave from the `isotty` branch of [yacchin1205/ep_weave](https://github.com/yacchin1205/ep_weave/tree/isotty), which bundles the API endpoints and the MCP plugin the gateway uses.
The VM never sees ep_weave itself or its credentials, and can read and write only under the project's title prefixes: its own, and any it shares with other projects, such as `common` for a list you keep across them.

```bash
isotty host epweave add --prefix myproject --prefix common
isotty up
```

Credentials live on the host in `~/.isotty/epweave.yaml`; the project setting is stored in:

```text
./.isotty/epweave.yaml
```

Inside the VM:

```bash
isotty-notes status
isotty-notes create 'myproject/design' --tags '#myproject' < memo.md
```

The agent also gets ep_weave's MCP tools as the `epweave` MCP server, with every write made as the project's author, named after its directory, and kept under the prefixes.

See [ep_weave design](docs/EPWEAVE.md).

GitHub:

The agent in the VM can push, fetch and work with pull requests, issues, workflow runs and repository settings of the repositories you name, through a relay that the host's daemon provides with your GitHub token.
The VM never holds the token and cannot reach any other repository. Each repository is pinned as `read`, `comment`, `write` or `admin`.

```bash
isotty host github add --remote origin --allow write
isotty up
```

The token lives on the host in `~/.isotty/github.yaml` (the `gh` CLI's token with the `repo` and `workflow` scopes will do; see the design doc); the project setting is stored in:

```text
./.isotty/github.yaml
```

Inside the VM:

```bash
isotty-github push -u origin HEAD
isotty-github pr create --title 'Add relay' --base main < body.md
```

See [GitHub design](docs/GITHUB.md).

GitLab:

The same relay exists for GitLab, self-hosted instances included: push, fetch, merge requests, issues, pipelines and project settings of the projects you name, with a token per instance kept on the host.

```bash
isotty host gitlab login --url https://gitlab.example.org   # prints which token to create, then asks for it
isotty host gitlab add --remote origin --allow write
isotty up
```

`login` keeps the token under `~/.isotty/projects/`, one file per project, so a fine-grained token scoped to that project's repositories fits; the project setting is stored in:

```text
./.isotty/gitlab.yaml
```

Inside the VM:

```bash
isotty-gitlab push -u origin HEAD
isotty-gitlab mr create --title 'Add relay' --target main < description.md
```

See [GitLab design](docs/GITLAB.md).

Bitbucket:

The same relay exists for Bitbucket Cloud: push, fetch, pull requests, pipelines and repository settings of the repositories you name, with an Atlassian API token kept on the host.

```bash
isotty host bitbucket login                                 # prints which token to create, then asks for it
isotty host bitbucket add --remote origin --allow write
isotty up
```

`login` keeps the token in `~/.isotty/bitbucket.yaml`; it is an Atlassian API token with scopes, which acts as you across your workspaces, so there is one for the host. The project setting is stored in:

```text
./.isotty/bitbucket.yaml
```

Inside the VM:

```bash
isotty-bitbucket push -u origin HEAD
isotty-bitbucket pr create --title 'Add relay' --destination main < description.md
```

See [Bitbucket design](docs/BITBUCKET.md).

Redmine:

The agent can read the issues, wiki pages and attachments of the Redmine projects you name, filtered on the host before they reach the VM: contact details and secrets are hidden by pattern, the people Redmine names get pseudonyms of their user ids, and the names a morphological analyser finds in the text are hidden. The filter misses some names, and every answer is recorded in the VM event log so you can look for them. The key stays on the host; PDF and image attachments reach the VM as their text, read on the host with poppler and tesseract.

```bash
isotty host redmine login https://redmine.example.org      # asks for your API key
isotty host redmine add --project infra
isotty up
```

`login` keeps the URL and the key in `~/.isotty/redmine.yaml`. The project setting is stored in:

```text
./.isotty/redmine.yaml
```

Inside the VM:

```bash
isotty-redmine issue list --status open
isotty-redmine issue view 101
```

As with Gmail below, every answer but the status waits for you in `isotty review` on the host, unless you approved its Redmine project: `isotty host redmine add --project infra --approve` approves `infra`, and no other project you pin beside it.

See [Redmine design](docs/REDMINE.md).

Gmail:

The agent can read the Gmail threads under the labels you name, and write reply drafts there if you allow it, filtered on the host as Redmine's answers are: every address is a pseudonym (`Me` for yours), and names, contact details and secrets in the text are hidden. It uses your own Google account, signed in on the host with `isotty host google-user login`, with an OAuth client you make for yourself in Google Auth Platform's Personal mode, which needs no verification by Google; `isotty host google-user login --help` shows how. The token stays on the host.

```bash
isotty host google-user login ~/Downloads/client_secret_XXXX.json   # once per account
isotty host gmail add --account you@example.com --label isotty/inquiries --draft   # asks for Gmail's scopes the first time; --draft: reply drafts, never sent
isotty up
```

`add` with another account adds it: a project may read several, each with its own labels. `--draft` is of the labels the `add` names, and of no other. In the VM a command then names the one it reads with `--account`.

`google-user login` keeps the token in `~/.isotty/google-user/<address>.json`. The project setting is stored in:

```text
./.isotty/gmail.yaml
```

Inside the VM:

```bash
isotty-gmail list --query is:unread
isotty-gmail count --query is:unread   # threads, messages and dates only, without waiting for your review
isotty-gmail view <thread>
isotty-gmail draft <thread> --body-file reply.txt   # waits in Gmail's drafts for you to send
```

The filter misses some names, so every answer the agent reads waits for you first, unless you approved the label a thread is under: `isotty host gmail add --account you@example.com --label isotty/inquiries --approve` approves that label, and no other. What an `add` says is all that holds of what it names: pin the label again without `--approve`, and its threads wait for you again. Read them on the host:

```bash
isotty review    # in the project; a pager: a approves, r withholds, :word hides the word from now on, q leaves the rest waiting
```

What the filter replaced is shown in reverse video. A word you hide with `:` is hidden in every answer of the project from then on, kept on the host only, in `~/.isotty/projects/<hash>.hidden-words`.

A line you approved once is not put before you again. An answer made of such lines alone, a thread read again unchanged, reaches the agent without waiting. In an answer that holds more, they are folded, and so are the lines it repeats further down, as a reply that quotes the mail it answers does; `o` shows them.

A model you run on the host can take the first look, as a reviewer. Install and start [local-jev](https://github.com/amithgc/local-jev) with the model that suits your machine (`local-jev models` lists them, its README says what each needs), and name it to isotty:

```bash
git clone https://github.com/amithgc/local-jev && cd local-jev
uv venv --python 3.12 .venv && uv pip install --python .venv/bin/python -e .
.venv/bin/local-jev serve --model llm-qwen3.5-2b      # the first start downloads the model; keep it running

isotty plugin reviewer add local-jev --model llm-qwen3.5-2b --threshold 0.6
```

It scores every answer that waits, in every project. One it scores under the threshold reaches the VM without you; the rest waits for you with its score beside it. Which model and which threshold are yours to choose, and a threshold of 0 passes nothing and only shows the scores, to choose one by; isotty does not vouch for what it passes. See [Review design](docs/REVIEW.md#reviewers).

See [Gmail design](docs/GMAIL.md), [Review design](docs/REVIEW.md) and [Google user design](docs/GOOGLE_USER.md).

Directories of the host:

The agent can list and read directories of your host that are not the project, notes, another repository, logs, without syncing them into the VM. It reads them through the host, read only, filtered as Redmine's and Gmail's answers are, and each read waits for you in `isotty review` unless you named the directory with `--approve`, which approves that directory and no other.

```bash
isotty host dir add notes ~/Documents/notes
isotty up
```

The project setting is stored in:

```text
./.isotty/dir.yaml
```

Inside the VM:

```bash
isotty-dir ls notes
isotty-dir read notes 2026/plan.md
```

Besides names, contact details and secrets, the filter hides IPv4 addresses and domain names, here and in what the agent reads of Redmine and Gmail. Rules of your own for [gitleaks](https://github.com/gitleaks/gitleaks), in `~/.isotty/gitleaks.toml`, are added to its default ones.

See [Directory design](docs/DIR.md).

Google:

The agent in the VM can use Google Docs, Sheets, Forms, Google Cloud and other Google APIs as a service account you choose, for what is shared with that account or granted to it and the scopes you pin.
The host keeps the account's key, or impersonates it with your gcloud login; the host's daemon hands the VM one-hour tokens.

```bash
isotty host google enable --key ~/Downloads/my-project-1234.json --scope documents.readonly
isotty host google enable --impersonate isotty@my-project.iam.gserviceaccount.com --scope cloud-platform
isotty up
```

`isotty host google enable --help` shows how to make the service account ready. A key is copied under `~/.isotty/google/`; the project setting is stored in:

```text
./.isotty/google.yaml
```

Inside the VM, tools that read `GOOGLE_OAUTH_ACCESS_TOKEN` run through the client:

```bash
isotty-google exec -- node tools/document-cli.js get <document-id>
```

Tools that read Application Default Credentials, such as the Firebase CLI, run the same way; `isotty runtime npm add firebase-tools` installs the CLI, and the service account needs `cloud-platform` among its scopes and the roles the deploy needs:

```bash
isotty-google exec -- firebase deploy --only hosting --project <project-id>
```

See [Google design](docs/GOOGLE.md).

AWS:

The agent in the VM can use AWS as an IAM role you choose, in its account, for what the role's policies allow.
The host assumes the role with your aws CLI; the host's daemon hands the VM one-hour credentials.

```bash
isotty host aws enable --role-arn arn:aws:iam::123456789012:role/isotty-agent [--profile <name>]
isotty up
```

`isotty host aws enable --help` shows how to make the role ready. The project setting is stored in:

```text
./.isotty/aws.yaml
```

Inside the VM, AWS tools run through the client, which points them at the gateway:

```bash
isotty-aws exec -- aws sts get-caller-identity
```

See [AWS design](docs/AWS.md).

Apps Script:

The agent in the VM can run functions of the Google Apps Script projects you name, as you, through a relay that the host's daemon provides with your login.
The VM never holds the token and cannot reach any other script.

```bash
isotty host gas add --script <script-id> --client ~/Downloads/client_secret.json \
    --scope https://www.googleapis.com/auth/spreadsheets
isotty up
```

The login lives on the host in `~/.isotty/gas/`; the project setting is stored in:

```text
./.isotty/gas.yaml
```

Inside the VM:

```bash
isotty-gas run <script-id> sendRequests '["<sheet-id>", "2026-10"]'
```

See [Apps Script design](docs/GAS.md).

DNS:

The agent in the VM can create, change and delete DNS records under the names you pin, in Cloud DNS or in Route 53, through a relay that the host's daemon provides with your gcloud login or your aws CLI.
The VM never holds a credential, sees only the records under the pinned names, and every change is recorded with the record before and after.

```bash
isotty host dns add --project example-project --name lab.example.org           # Cloud DNS
isotty host dns add --provider route53 --name lab.example.org [--profile work]  # Route 53
isotty up
```

A project's names are at one of the two. `isotty host dns add --help` tells what the aws identity needs.

The project setting is stored in:

```text
./.isotty/dns.yaml
```

Inside the VM:

```bash
isotty-dns set A app.lab.example.org 203.0.113.10
isotty-dns delete A app.lab.example.org
```

`isotty host dns show` lists the records the VM created that still exist, and `isotty down` warns about them.
See [DNS design](docs/DNS.md).

Child VMs:

The agent in the VM can create disposable VMs next to it, for a test server with a public hostname or for more CPU and memory, within the size you agree to.
A child takes SSH from its parent only, with a key that exists only there, and is deleted when the parent stops or goes down.

```bash
isotty host children add --machine-type e2-standard-8
isotty up
```

The project setting is stored in:

```text
./.isotty/children.yaml
```

Inside the VM:

```bash
isotty-child create web --machine-type e2-standard-8 --expose 80 --expose 443
isotty-child ssh web -- sudo apt-get install -y nginx
isotty-child delete web
```

See [Child VM design](docs/CHILD.md).

DOK tasks:

The agent in the VM can run a command on a GPU of [Sakura's Koukaryoku DOK](https://www.sakura.ad.jp/koukaryoku-dok/), for LLM inference or training, within the plans, the number of tasks at once and the time limit you agree to.
The host runs the task with your API key, hands it its input by a URL that expires, and brings back its output and the files it left; a task that waits or runs is cancelled when its VM stops, goes down or powers itself off.

The host runs the tasks with an API key of Sakura Cloud and hands them their input through a bucket of Sakura's object storage. `login` asks for the two keys, tries them, and keeps them on the host in `~/.isotty/dok.yaml`:

```bash
isotty host children login --dok-bucket my-bucket        # asks for the API key and the bucket's key; --help says how to make them
isotty host children add --dok-plan h100-80gb            # one H100, one task at a time, 30 minutes
isotty host children add --dok-plan v100-32gb --max 2 --time-limit 2h
isotty up
```

The project setting is stored with the child VMs', in:

```text
./.isotty/children.yaml
```

Inside the VM, with the client of the child VMs:

```bash
isotty-child run eval --plan h100-80gb --image pytorch/pytorch:2.5.1-cuda12.4-cudnn9-runtime --input ./eval -- python3 eval.py
isotty-child list
isotty-child logs eval
isotty-child fetch eval ./results
isotty-child delete eval
```

See [Child VM design](docs/CHILD.md#dok-tasks).

Xcode:

On a Mac with Xcode, the agent in the VM can build and test the project's iOS and macOS apps, install them on your devices, and archive and upload them to App Store Connect, with your Xcode and your signing, within the operations, destinations, devices and teams you agree to.
The host builds its synced copy of the project; the build output, archives and signing stay on the host.

```bash
isotty host xcode enable --allow test --allow install --destination simulator --destination device --device <udid> --team <team id>
isotty up
```

The project setting is stored in:

```text
./.isotty/xcode.yaml
```

Inside the VM:

```bash
isotty-xcode test --project ios/App.xcodeproj --scheme App --destination "platform=iOS Simulator,name=iPhone 17"
isotty-xcode install --project ios/App.xcodeproj --scheme App --device <udid>
```

See [Xcode design](docs/XCODE.md).

App Store Connect:

The agent in the VM can read App Store Connect for the apps you name: the versions on the App Store and their states, the "What's New" of a version in each language, where its review stands, whether an uploaded build was processed and where it stands in TestFlight, the submissions to App Review so far, and what you told App Review for a version. It is read only; the API key stays on the host. What you told App Review is filtered as Redmine's and Gmail's answers are, never with the contact or the demo account in it, and waits for you in `isotty review` unless you named the app with `--approve`, which approves that app and no other.

```bash
isotty host appstore enable --key ~/Downloads/AuthKey_ABC123DEFG.p8 --key-id ABC123DEFG   # once per host
isotty host appstore add com.example.app
isotty up
```

The key is an individual API key of App Store Connect, which reads what you may there; `isotty host appstore enable --help` shows how to make one. With keys for several teams, give each a name with `--profile <name>` at `enable`, and name it again at `add`. The project setting is stored in:

```text
./.isotty/appstore.yaml
```

Inside the VM:

```bash
isotty-appstore version --platform ios
isotty-appstore build 2026.12.15 2026121501 --platform ios
isotty-appstore reviews
isotty-appstore review-notes 2026.10.7 --platform ios
```

See [App Store Connect design](docs/APPSTORE.md).

SSH hosts:

The agent in the VM can log in over SSH to a machine on your network, a Raspberry Pi on your LAN for one, while your host is on that network.
`add` logs in once with your own credentials: you confirm the machine's host key there, and a key made for this project and this machine goes into its `authorized_keys`. Your own keys never enter the VM, and the audit log records when the agent was connected to which machine.

```bash
isotty host ssh add pi --host raspberrypi.local --user pi
isotty up
```

The project setting is stored in:

```text
./.isotty/ssh.yaml
```

Inside the VM:

```bash
ssh pi uname -a
rsync -a dist/ pi:app/
```

`--key-type ecdsa` makes the key ECDSA for an OpenSSH older than 6.5, which has no ed25519.
`isotty host ssh remove pi` takes the key out of the machine again; `--force` forgets a machine that is gone.
See [SSH host design](docs/SSH.md).

Browser:

The agent in the VM can operate a web application you are logged in to, with Playwright, in a Chrome window on your host: to record how it is used by someone signed in, say.
You name the sites. When the agent connects, a Chrome window with a profile of its own opens, empty; the agent goes to the site its work is at, and you log in there. The login stays in that window, which has none of your everyday browser's tabs or logins, and goes with it: when you close it, when you change the sites, and when the VM stops.

```bash
isotty host browser add https://review.example.dev
isotty up
```

The project setting is stored in:

```text
./.isotty/browser.yaml
```

Inside the VM:

```js
const browser = await chromium.connectOverCDP('ws://127.0.0.1:61001/browser/devtools');
const page = browser.contexts()[0].pages()[0];
```

Within the sites the agent acts as you, and what the window shows goes to the VM as the agent takes it, without the filter and without your review: name a site with that in mind.
isotty holds back a move out of the sites that follows what the agent did, and reading the browser's cookies, which would take your login into the VM. Outside the sites, as on the way through a login, the window is yours alone to operate. The audit log records every move, click, key and capture. The host needs Google Chrome.
See [Browser design](docs/BROWSER.md).

External commands:

The agent in the VM can run a command you keep on your host without seeing it: a tool of your own, or one that holds your credentials.
You register it with a skill that tells the agent how to use it; the agent runs `isotty-extcommand-<name>` with any arguments, in your host's copy of the project, and gets its output and exit code.

```bash
isotty host extcommand add mytool --skill ~/tools/mytool/SKILL.md -- mytool --profile work
isotty up
```

Inside the VM:

```bash
isotty-extcommand-mytool report --since 2026-12-01
```

The registration stays on your host and is not synced. The audit log records every run with its arguments and exit code.
See [External command design](docs/EXTCOMMAND.md).

Open:

The agent can open a URL in your browser: `isotty-open <url>` in the VM shows it on the host while the VM runs, and the shell `isotty attach` opens has `BROWSER` set to it, so a click in Codex or `gh` does the same. `http` and `https` only; every open is in the audit log. `isotty-open <path>` with a file under `/workspace` shows your synced copy of it in the browser, a Markdown report as a page with its figures, so what the agent wrote reaches you without a server and without leaving your machine. Click a line, a paragraph or a spot of an image there, or drag over an area of a PDF's page, to leave a comment: it lands in `.isotty/reviews/` and the sync carries it to the agent, which reads it with `isotty-open reviews`. You can also write on the file by hand, on a tablet with a pen: the viewer shows a code for the tablet to read, and what you write comes back as a picture under `.isotty/handwriting/`, which the agent reads the same way. The picture passes between your browser and the tablet through `annone.opeco.link`, encrypted so that the service cannot read it, and only once you have chosen to write by hand and said that the tablet is yours.

Private container images:

`isotty host docker add --repo registry.example.org/team/base` lets the VM pull images of that repository with `isotty-docker pull registry.example.org/team/base:1.2`, and with `--allow write` push to it with `isotty-docker push`. The host's Docker talks to the registry, with its own login and from its own network, so the VM holds no registry credential and a registry behind a VPN is in reach; nothing stays in the host's Docker afterwards unless `~/.isotty/docker.yaml` says pushed images may, and every push is in the audit log.

See [Docker design](docs/DOCKER.md).

opeco notifications:

When an agent is configured, `isotty up` also installs [opeco](https://github.com/yacchin1205/opeco-link) in the VM and registers it as the agent's `opeco-link` MCP server, so the agent can keep you informed on your phone while your machine sleeps.
Pairing happens once: the QR page opens in your browser through the host's daemon.
The agent is reminded to pair as you hand it work, unless that is only a quick question.
What you write from the app reaches an agent that has ended its turn too, within a minute, as long as the VM runs.
While no terminal is attached to the agents' session, after a wake or once you closed yours, an agent that ends a turn is reminded that you do not see what it wrote there, you are notified of an approval it waits for, and a question it would ask in the terminal is sent to you through opeco.
`isotty host opeco disable` keeps it out of a project's VM, and `enabled: false` in `~/.isotty/opeco.yaml` out of all of yours.

See [opeco design](docs/OPECO.md).

Optional agent install config:

```text
./.isotty/agent.yaml
```

```bash
isotty runtime agent add claude
isotty runtime agent show
```

Optional post-install script:

```text
./.isotty/post-install.sh
```

If present, it runs in the VM on every `up`, after sync is ready.
It runs with `sudo`. A script that must do something only once checks for itself that it has done it.

```bash
isotty runtime post-install path
```

Optional GCP VM shape:

```text
./.isotty/vm.yaml
```

Example:

```yaml
provider: gcp

gcp:
  machine_type: e2-standard-8
  boot_disk_size: 200GB
  image_family: ubuntu-2404-lts-amd64
  image_project: ubuntu-os-cloud
```

Or update it from the CLI:

```bash
isotty vm gcp show
isotty vm gcp set --machine-type e2-standard-8 --boot-disk-size 200GB
```

## Files for the VM Home

Files placed under `~/.isotty/home` on the host are copied into the home directory of the VM on every `isotty up`, with the same relative paths, so every VM has the host's copies. This is how personal instructions reach the agents, for example `~/.isotty/home/CODE_POLICY.md` and a `~/.isotty/home/.claude/CLAUDE.md` that tells Claude to read it.

The directory must hold copies: `isotty up` stops if it finds a symbolic link, naming the link. They are copied after the agents' saved state is restored, and over it.

## What Is Not Synced

The sync keeps some of the project on your machine: files that usually hold secrets, such as `.env`, `.npmrc`, `*.pem` and `*.key`, directories such as `.ssh/` and `.aws/`, and what is large and made again in the VM, `node_modules/` and `.venv/`. The agent is told which of them your project holds, so it does not mistake one for a file that is missing, and asks you when its work needs one.

If a file of those is one the VM should have, a `.env` that holds settings and no secret say, let it through for this project:

```bash
isotty host sync show                       # what is kept, what you let through, what is not synced now
isotty host sync add config/.env '.env.*'   # a path, or a pattern for names at any depth
isotty host sync add /node_modules/         # a directory, here the project's own
isotty host sync remove '.env.*'
isotty up                                   # the sync follows
```

A secret is better left on your machine: let the agent use it through the host instead, with one of the relays above or a [command of your own](docs/EXTCOMMAND.md).

## Sync Modes

Default:

```bash
isotty up
```

One-way mode:

```bash
isotty up --sync one-way-safe
```

## Local State

IsoTTY stores local state under:

```text
~/.isotty
```

## Docs

What IsoTTY is, as agreed between the human and the agents who work on it:

* [Who can do what](docs/model/usecase.svg)
* [The data it keeps](docs/model/data.html), to open in a browser from a clone

How each part is designed:

* [VM design](docs/VM.md)
* [Sync design](docs/SYNC.md)
* [Forward design](docs/FORWARD.md)
* [ep_weave design](docs/EPWEAVE.md)
* [GitHub design](docs/GITHUB.md)
* [GitLab design](docs/GITLAB.md)
* [Bitbucket design](docs/BITBUCKET.md)
* [Redmine design](docs/REDMINE.md)
* [Gmail design](docs/GMAIL.md)
* [Review design](docs/REVIEW.md)
* [Google user design](docs/GOOGLE_USER.md)
* [Google design](docs/GOOGLE.md)
* [AWS design](docs/AWS.md)
* [Apps Script design](docs/GAS.md)
* [DNS design](docs/DNS.md)
* [Child VM design](docs/CHILD.md)
* [Xcode design](docs/XCODE.md)
* [App Store Connect design](docs/APPSTORE.md)
* [SSH host design](docs/SSH.md)
* [Browser design](docs/BROWSER.md)
* [External command design](docs/EXTCOMMAND.md)
* [Docker design](docs/DOCKER.md)
* [opeco design](docs/OPECO.md)
* [Wake design](docs/WAKE.md)
* [Audit design](docs/AUDIT.md)
* [Agent design](docs/AGENT.md)
* [Runtime design](docs/RUNTIME.md)
* [Contributing](CONTRIBUTING.md)
