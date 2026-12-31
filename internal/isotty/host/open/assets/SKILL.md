---
name: isotty-open
description: Show a URL or a file of this workspace to the human on the host with the isotty-open command, and read the comments they leave on it. A URL opens in their browser; a file under /workspace opens there as the synced copy in a viewer where the human can comment on a line, a paragraph, a spot of an image or an area of a PDF's page, so a figure, a report, a paper or a notebook you wrote needs no server and leaves the machine for nowhere. `isotty-open reviews` lists their comments with file and line. It is the BROWSER of the agents' session, so gh, Python's webbrowser and your own "open in browser" use it without being told.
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
waits for the sync to carry it over and shows its copy in a viewer, a PNG
as an image, a Markdown report as a page with the images it refers to by
relative path, a PDF page by page, a video or a sound as a player, a Jupyter notebook as its
cells with their outputs, figures and tables included, any other text line
by line. Nothing is uploaded anywhere,
and no server is needed. Only paths under `/workspace`, and only what the
sync shares: secrets, keys and the like stay out of it on both sides. What
you wrote is shown inert; a script in an HTML file does not run, and HTML
is shown as text.

## Comments from the human

In the viewer the human can comment on a line or a range of a text, on a
paragraph, heading or list item of a Markdown page, on a spot or an area
of an image or of a PDF's page, on a moment of a video or a sound, in a
notebook's cell on lines of its code or on one of its outputs, by its
lines where it is text, or on the file as a whole. The comments reach this VM through
the sync, as `/workspace/.isotty/reviews/<path>.jsonl`. After you showed
a file, and before you report, read them:

```
isotty-open reviews              # every unresolved comment, by file
isotty-open reviews docs/report.md
```

Each comment names its place as the file was when it was written:
`L12-14`, `(31%, 62%)` on an image, `page 3 area (40%, 20%) 30%x5%` on a
PDF with the text in the area, which finds the place in the source you
made the PDF from, `cell 3 L2`, `cell 3 output 1 L4-5` or
`cell 3 output 2` in a notebook, the lines counted in the cell's code or
in that output. When the file has changed since, the listing says so: the
place is then of the file as it was. Act on the comments, say in your report what
you did about each, and leave marking them resolved to the human. Do not
edit the files under `.isotty/reviews/`.

The human can also write on the file by hand, on a tablet: a circle round
a figure, an arrow, a correction. The listing has that as
`written by hand`, with the path of a picture under
`/workspace/.isotty/handwriting/`: a part of the file as the human saw
it, with what they wrote on it. Read the picture as an image, find in the
file what it shows, and act on it as on a comment. Do not edit or remove
those files either: the human removes a picture in the viewer.

When it refuses, or the host is not reachable, put the URL or the path in
your report for the human to open. Every open is recorded in the audit log
the human reads.
