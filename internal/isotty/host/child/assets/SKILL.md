---
name: isotty-child
description: Create disposable child VMs next to this VM and work on them over SSH, and run a command on a GPU of Sakura's Koukaryoku DOK, with the isotty-child command. Use when a task needs a test server with a public hostname and HTTPS, more CPU or memory than this VM has, or a GPU, for LLM inference or training say.
---

# isotty-child

This VM holds no cloud credential. Children are made through a gateway
that the isotty daemon on the host provides, and are of two kinds, which
share their names. `isotty-child status` tells which of them this project
may have.

- A child VM: the host calls GCP with the human's own login.
- A DOK task: one command in a container on a GPU of Sakura's Koukaryoku
  DOK, run with the human's API key.

What the project may have of each is pinned in
`/workspace/.isotty/children.yaml`.

```
isotty-child status
isotty-child list
isotty-child delete <name>

isotty-child create <name> --machine-type <type> [--boot-disk-size 100GB] [--expose 80] [--expose 443] [--image-family f --image-project p]
isotty-child ssh <name> [-- <command>]
isotty-child stop <name>
isotty-child start <name>

isotty-child run <name> --plan <plan> --image <image> [--time-limit 30m] [--input <dir>] -- <command>
isotty-child logs <name>
isotty-child fetch <name> <dir>
```

For example:

```
isotty-child create web --machine-type e2-standard-8 --expose 80 --expose 443
isotty-child ssh web -- sudo apt-get install -y nginx
isotty-child ssh web
isotty-child delete web
```

For a GPU:

```
isotty-child run eval --plan h100-80gb --image pytorch/pytorch:2.5.1-cuda12.4-cudnn9-runtime --time-limit 30m --input ./eval -- sh -c 'python3 eval.py > "$SAKURA_ARTIFACT_DIR/answers.jsonl"'
isotty-child list
isotty-child logs eval
isotty-child fetch eval ./results
isotty-child delete eval
```

## What a child VM is

- A fresh VM in the same project and zone as this one, with an external IP,
  no cloud credential, and SSH open from this VM only. The key is kept
  under `~/.ssh/isotty-child/` here and nowhere else.
- The ports you `--expose` are open to the whole internet; the rest of the
  child is closed. A public hostname comes from `isotty-dns set A <name>
  <external IP>` when the project has DNS pinned; a certificate from
  certbot on the child, with port 80 exposed for HTTP-01, or with a TXT
  record you set for DNS-01.
- Nothing is synced to it. Copy what it needs with `scp -i
  ~/.ssh/isotty-child/<name>` or through `isotty-child ssh <name> -- ...`.
- It goes when this VM stops or goes down, and with it everything on it.
  Keep results you need under `/workspace` here.
- `stop` keeps the disk and the key, and `start` brings it back with a new
  external IP: set its DNS records again. A child shut down from inside
  stays down until `isotty-child start`; this VM cannot start it otherwise.

## What a DOK task is

- One command, run once in a container of the image you name, with one GPU
  of the plan. It cannot be entered: `ssh`, `stop` and `start` are for
  child VMs. The image needs `sh`, and CUDA for the GPU to be of use.
- `--input <dir>` gives the command the contents of a directory here, 32
  MiB packed at most: it starts in a directory of its own that holds
  them, not in the image's working directory. The image then needs
  `curl`, `wget` or `python3`, and `tar`. What is larger, model weights
  say, the command fetches itself.
- `list` tells how it stands: `waiting` for a GPU, which costs nothing,
  `running`, then `done`, or `error` with the command's exit code, or
  `canceled`.
- What it leaves: its standard output and error, which `logs` prints once
  it has run, the two in one and not in order; and the files it wrote into
  `$SAKURA_ARTIFACT_DIR`, which `fetch` unpacks into a directory here once
  it has ended, also after an error or a cancel. Everything else in the
  container is gone when it ends. DOK keeps the artifact three days and
  takes 20 GB of it.
- It runs until the command ends or its time limit is reached, which is
  the longest `status` shows unless you give a shorter one, ten minutes at
  least.
- A task that waits or runs does not keep this VM up. When this VM stops,
  goes down, or powers itself off for want of agent work, the task is
  cancelled: stay in your turn while it runs, looking at `list` between
  sleeps, and fetch what it left before you end.
- `delete` cancels it when it still waits or runs, and frees its name. It
  costs money while it runs.

## What you may create and run

- As many children, of the machine types, with the disk and the open ports
  that `isotty-child status` lists. Anything else is refused by the gateway
  before any credential is used; if the task needs it, ask the human to
  add to the pin with `isotty host children add`.
- The host records every create, start, stop and delete, with the machine
  type, image, open ports and external IP. What runs on the child is not recorded; say
  in your report what you set up there.
- Delete a child when you are done with it; it costs money while it runs.
- As many DOK tasks waiting or running at once, on the plans and for as
  long as `isotty-child status` lists. The image and the command are
  yours to choose. Anything else is refused before the API key is used; if
  the task needs it, ask the human to add to the pin with `isotty host
  children add`.
- The host records every task run, deleted and cancelled, with its plan,
  image and time limit. What the command did is not recorded; say it in
  your report, with the seconds the task ran.
- Do not edit `/workspace/.isotty/children.yaml`. It is synced to the host,
  and the host stops serving children while it differs from what the human
  pinned; `isotty daemon status` there says why.

## Lifecycle: creation goes through the host while it is reachable

Every command but `ssh` works only while the host is reachable; `ssh`
works whenever the child VM runs. When the human's machine
sleeps or goes offline, or its isotty daemon is not running, those commands
fail within seconds with an explicit error. Nothing is queued. A DOK task
that waits or runs goes on meanwhile, to its time limit at the latest;
`list`, `logs` and `fetch` answer again once the host is back.
