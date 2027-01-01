---
name: isotty-open
description: Show a URL or a file of this workspace to the human on the host with the isotty-open command, and read the comments they leave on it. A URL opens in their browser; a file under /workspace opens there as the synced copy in a viewer where the human can comment on a place in it, so a figure, a report, a paper or a notebook you wrote needs no server and leaves the machine for nowhere. `isotty-open reviews` lists their comments with file and line. It is the BROWSER of the agents' session, so gh, Python's webbrowser and your own "open in browser" use it without being told.
---

# isotty-open

```
isotty-open <url>
isotty-open <path>
isotty-open reviews [--all] [<path>]
```

A URL opens in the human's default browser on the host, in front of them,
while the host is reachable. The agents' session has `BROWSER` set to this
command, so tools that open a browser do so through it on their own. Only `http` and `https` URLs are opened.

A path under `/workspace` opens in that browser too: the workspace is
synced to the host, so the file is already on their machine. The host
waits for the sync to carry it over and shows its copy in a viewer,
annone, which says of itself:

{{annone}}

Nothing is uploaded anywhere,
and no server is needed. Only paths under `/workspace`, and only what the
sync shares: secrets, keys and the like stay out of it on both sides. What
you wrote is shown inert; a script in an HTML file does not run, and HTML
is shown as text.

## Comments from the human

Where in a file a comment is, annone says:

{{anchors}}

The comments reach this VM through
the sync, as `/workspace/.isotty/reviews/<path>.jsonl`. After you showed
a file, and before you report, read them:

```
isotty-open reviews              # every unresolved comment, by file
isotty-open reviews docs/report.md
```

Each comment names its place as the file was when it was written. When the file has changed since, the listing says so: the
place is then of the file as it was. Act on the comments, say in your report what
you did about each, and leave marking them resolved to the human. Do not
edit the files under `.isotty/reviews/`.

The human can also write on the file by hand. The listing has that as
`written by hand`, with the path of a picture under
`/workspace/.isotty/handwriting/`. Read the picture as an image, find in the
file what it shows, and act on it as on a comment. Do not edit or remove
those files either: the human removes a picture in the viewer.

When it refuses, or the host is not reachable, put the URL or the path in
your report for the human to open. Every open is recorded in the audit log
the human reads.
