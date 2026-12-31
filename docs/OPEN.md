# Open Design

The VM has no display, but the human on the host has a browser. IsoTTY
lets the agent open a URL there: `isotty-open <url>` in the VM asks the host
gateway, which runs the host desktop's opener. The shell `isotty attach`
opens has `BROWSER` set to the command, so `gh`, Python's `webbrowser`
and an agent's own "open in browser" reach the host without being told.
A file the agent wrote under the workspace is shown the same way, as the
host's synced copy, in a viewer where the human can comment on it for the
agent to read. A link an agent prints is the terminal's business:
Codex marks a URL up as an OSC 8 hyperlink, the human's terminal opens it
on a click, and the VM's tmux relays it (see [VM.md](VM.md)).

```text
VM:   isotty-open https://...   (BROWSER=/usr/local/bin/isotty-open)
      isotty-open /workspace/figs/plot.png
        --POST /open--> 127.0.0.1:61001 ==ssh -R==> host gateway --> open / xdg-open
```

## What is opened

Any `http` or `https` URL. The tab appears in front of the human, who is
the one to judge it and the one who can close it; a URL that should not have
been opened is a mistake that ends there. Other schemes are refused, since
the host's opener would hand them to other applications (`file:`,
`vscode:`, `mailto:`). A refusal, like a host that cannot be reached, tells
the agent to put the URL in its report instead.

Every accepted open is recorded in the VM event log as `open-url`, so
`isotty audit logs` shows what the VM asked the human's browser to show.

## Files

`isotty-open <path>` with a path under the workspace shows the file in the
same browser. The workspace is synced to the host (see [SYNC.md](SYNC.md)),
so the file is on the human's machine already: the gateway flushes the sync
session, maps the path onto the project directory, and opens an `http` URL
under which the host daemon serves the host's copy. No server runs in the
VM and nothing leaves the machine, which is why the agent is told to show
figures and reports this way rather than through a service. What does
leave it is a picture the human has passed to a device of theirs to write
on by hand, which is their doing and not the agent's (see
[Writing by hand](#writing-by-hand)).

The file is served, not handed to the desktop opener: a `file:` URL would
be a double-click, and the VM chooses the file's name, content and mode,
so a `.command`, an app bundle or a script with its x bit set would run
instead of being shown. Served over `http`, the browser renders what it
can and offers the rest as a download, which is the posture every URL open
already has.

What opens is the viewer, a page of the file server's own, in which the
human reads the file and comments on it (next section). The viewer is
[annone](https://github.com/yacchin1205/annone), a viewer made for an
agent to show a file to a human, which isotty takes in as it is published
and does not keep a copy of (see [The viewer's code](#the-viewers-code)).
The page holds nothing of the file: it tells the viewer which file to
read from the server and how to show it, and the viewer puts it on the
page in the browser as what it is. A Markdown file is shown as a page,
since that is what a report the agent writes most often is, with raw HTML
in the source left out and nothing that needs a script, such as a diagram
or formula block, rendered; an image as an image; any other text, HTML
included, line by line as text; a Jupyter notebook as its cells with what
they printed and drew, since a notebook is read for its outputs as much as
for its code; a PDF page by page (see [PDF](#pdf)); a video or a sound in
a player; what is none of those, a binary, is not shown, and is commented
on as a whole. How a file is shown is the server's to say, by its name
and, for a text, by what it holds. A path a Markdown file
names leads to the neighbour under the same prefix, resolved and checked
like any other: an image to the file itself, a link to its page. A link
opens in a window of its own, so that the page keeps the place read and a
comment being written; one to a place in the page itself stays in it.

An image is fitted to the width of the window at first, which shows the
whole of it and loses the detail of a large one: a screenshot of a wide
table, a diagram, a figure with small labels. The header has a button
that shows it at its own size instead, steps to a larger and a smaller
scale, and a field for a scale of the human's own, in percent of the
image's pixels. A scaled image scrolls within the content, with the
comments still beside it, and a change of scale keeps what was in the
middle of the view there. A spot or an area is kept in fractions of the
image, so a comment is on the same place at any scale.

What the VM wrote is shown inert. The viewer and the script that gives it
the file are the server's code, so they run, under a
`Content-Security-Policy` of `default-src 'none'` with `script-src`,
`style-src`, `connect-src`, `font-src`, `media-src` and `frame-src` set to
`'self'` and `img-src` to `'self' data:`: the page loads nothing but what
this server holds and reaches no other site, and no inline script runs.
What the VM wrote enters that page only as what the viewer makes of the
file it reads: text, an `<img>`, a player, a Markdown page made element
by element, a notebook's cells, or PDF.js's drawing of a PDF. An image a
notebook holds is put on the page from the file itself, as `data:`, which
loads nothing; an HTML output, a data frame's table most often, is put in
a frame that runs no script and is under the page's policy as well, so
the styles such an output brings are not applied and it shows as a plain
table. What needs a script does not run there: a widget is shown as not
shown, and an interactive plot's HTML shows only what it holds without
one. The file itself, under `raw/`,
carries a policy of `sandbox`, so a script in an HTML or SVG file does not
run and the document has no origin to read the server with, and of
`default-src 'none'` with the same `'self'` sources;
`X-Content-Type-Options: nosniff` keeps a file what its name says. No
`Cross-Origin-Resource-Policy` is sent: the sandbox leaves such a page
with an opaque origin, and the policy would count the page's own images as
foreign. The file server listens on a loopback port
of its own that is not forwarded into the VM, answers only requests
addressed to that port, and puts a random prefix in its paths; it lives as
long as the daemon's connection to the VM. The VM cannot open that server
by `url`, only a file by its path.

The path must be under the workspace as the VM names it, and the file must
be a regular file under the project as the host finds it: a symlink that
leads out of the project is refused, because the VM can make one and the
sync carries it, and every request to the file server resolves the path
again and serves the file it checked. A file the sync keeps on the host
(see [SYNC.md](SYNC.md): `.env`, keys, `.ssh/`, the audit archives and the
like) is not on the VM's side and is not shown; the refusal says that it
is not synced, as the agent is told of every such file anyway, so that it
does not take the file for absent. No refusal names a host path.
The event log records the file's real path as the VM names it, never the
server's URL.

## Review

Telling an agent where in a file something is wrong is tedious in words;
in the viewer the human points at it. A line or a range of a text, a
paragraph, heading or list item of a Markdown page (each is the source
lines it came from), a spot or an area of an image or of a PDF's page, a
moment of a video or a sound, in a cell of a notebook lines of its code
or one of its outputs, by its lines where it is text, or the file as a
whole takes a comment, which the human can later edit, mark resolved or
delete.

What the human selects by dragging is left selected to copy, not taken for
a block to comment on. A text, a Markdown page or a notebook has a button
that copies the file as it is, and each code block of a Markdown page its
own, since a page shows the text in a table or as rendered and what a
selection copies from it is not the source.

A button of a Markdown page shows its source in its place, line by line as
a text, for a part of it to be selected and copied as Markdown, and shows
the page again. Both are made of the same file and are the same lines,
so the place read is kept and a comment made in one is marked in
the other. What is selected over several lines of a text, here, in a text
file or in a notebook's code, is copied as those lines: the browser's own
copy of a table's rows leaves the empty ones out, which in Markdown runs
paragraphs together.

The comments are kept beside the project, one file per reviewed file:

```text
<project>/.isotty/reviews/<path>.jsonl
```

```json
{"id":"1d07…","at":"2026-11-08T13:52:59Z","anchor":{"lines":[2,3]},"body":"…","file_sha256":"sha256:…","resolved":false}
```

The anchor is as the viewer says a place: `lines`, `point` or `rect` in
fractions of the image's size, the same with the `page` of a PDF, counted
from 1, and a `rect` with the text in it as `quote`, `time` in seconds,
`cell` with `part`, which is `source` with `lines` of the cell's code or
`output` with the `output`, counted from 1, and `lines` of it where it is
text, or empty for the whole file. It names the place as the file was
then; `file_sha256` says whether the file has changed since.

`.isotty/` is synced, so the comments reach the VM as files and no channel
of their own is needed; they reach it with the next sync.
`isotty-open reviews [--all] [<path>]` in the VM lists them by file and
place, says when the file changed since, and leaves resolved ones out
unless asked. The host writes these
files, through the viewer; the agent's skill tells it to read them and
leave them alone, so that the two never edit the same file and the sync
has nothing to reconcile. The directory is in the workspace, so this is
an instruction to the agent, not something the host enforces: an agent
that edits a file there edits what the viewer shows and what it reads
back as the human's words. Whether the directory is committed is the
project's business, as with the rest of `.isotty/`.

The viewer tells the page what the human did, and keeps nothing itself:
the page has the server keep it and gives the viewer the comments as they
are kept then. It talks to the file server under its token (`reviews/<path>`),
which pages of other sites in that browser do not know, and only about
files the server would show, located the same way. The comments file is
reached without following a symlink: the host made every directory on the
way to it, so a link there is the VM's, and a path through one is refused
rather than written somewhere else. The comments are the
human's words and are not in the audit log, which records what the VM did.

## Writing by hand

A circle round a figure, an arrow, a correction in the margin say what a
comment in words does not. The viewer has a button for writing on the
file by hand, on a device suited to it, a tablet with a pen: it shows a
code, the device reads it and opens a page, the human says in the viewer
that the device is theirs, and the device is handed a picture of a part
of the file: an image whole, the page of a PDF they are at, of a text a
sheet's worth from where the window begins. What they write on it comes
back to the viewer as a picture.

The pictures are kept beside the project as the comments are, the
pictures as files, since a picture is what the agent reads:

```text
<project>/.isotty/handwriting/<path>.jsonl
<project>/.isotty/handwriting/<path>/<id>.jpg
```

```json
{"id":"1d07…","at":"2026-12-31T13:52:59Z","file_sha256":"sha256:…"}
```

`file_sha256` is of the file the page showed, which the picture is of,
not of the file when the picture came back: writing takes minutes, and
the agent may have changed the file meanwhile.

They are in a directory of their own: beside the comments, the list of
one file would have the name of the comments of another, a file named
`<path>.handwriting`. A picture is a JPEG image, which is what the device
sends; anything else is refused, since the agent is told it reads an
image. The picture is written before the list names it and removed after
the list stops naming it, so what the list names is there.
`isotty-open reviews` lists them with the comments, each as the path of
its picture, and the agent's skill tells it to read the picture and, as
with the comments, to leave the files alone. They are reached without
following a symlink, as the comments are, and are not in the audit log.

Between the viewer and the device the pictures pass through the review
tool of [annone](https://github.com/yacchin1205/annone) at
`annone.opeco.link`, which is the one place the viewer page reaches
beyond the file server, and the page's policy names it. What is so of it:

* nothing is asked of it until the human chooses to write by hand. Then
  the page asks it to pair, with identifiers made at random and nothing
  of the file: that the page was there is known to it from then
* a picture is made and sent only after the human has said in the viewer
  that the device that read the code is theirs. Without the three things
  the human does, the button, the code read, the device accepted, no
  picture leaves the machine, and the VM can do none of them
* the pictures are encrypted in the page and on the device, with keys
  that are in the two pages' memory alone. The review tool keeps the
  encrypted form for minutes and has no key to it: its
  [privacy policy](https://annone.opeco.link/privacy) says what it keeps
* the code is good for seconds and for one device, so one who sees it on
  a shared screen has to read it then, and is seen in the viewer before
  anything is handed over

There is no setting that turns it off. [opeco](OPECO.md) has one because
it acts without the human: it is installed, pairs, and sends from the VM.
Writing by hand is the human's own act each time, and a switch for it
would keep the human from what they chose to do, not the agent.

## PDF

A PDF is what an agent hands over when the report is a paper, a slide
deck or a form, and what the human wants to point into as much as into a
figure. The browser's own PDF viewer cannot be pointed into: the page
learns neither where it scrolled nor at what zoom. So the viewer draws
the PDF itself, with PDF.js, the PDF renderer of Firefox, in the browser,
and the human comments on a page as on an image. Drawing it on the host
would need a renderer there, poppler say, which the host does not have
and Go does not offer.

A comment on an area quotes the text PDF.js finds in it. The PDF is most
often made from a source the agent wrote, LaTeX or Markdown, and the
quote is what finds the place there, and again when the PDF has been
made anew and the page and the area have moved. A drag is a comment, so
the PDF's text is not selected to copy.

Every page has its place at its size when the PDF opens, so that a
comment's mark has where to go, and a page is drawn when it comes near
the screen, so that a long PDF opens at once.

The pages are fitted to the window at first, and take a scale as an
image does, with the same button, steps and field: small print, a dense
table, a figure in a paper. A scale is in percent of a page's own size,
its points at 72 to the inch, so each page of a PDF of mixed sizes keeps
its proportion to the others. A page is drawn anew at each scale, with a
dot for each dot of the screen: stretching the drawing it had would blur
the very detail the human scaled it for. The scales end at 400 percent:
at twice that, the drawing of an A4 page on a dense screen is longer
than a browser lets a canvas be.

A toolbar in the header moves to the first, the previous, the next, the
last or a typed page, and says which page is shown, the one that takes
the most of the screen. It searches the text of every page as well,
case aside, and marks each match where its text is on the page, since
the browser's own search does not see into a drawing; Ctrl-F or ⌘F goes
to it. The text a search reads is the one a quote is taken from.

PDF.js runs under the viewer's policy unchanged. It is served by the file
server, from what the build embedded, so `script-src 'self'` admits it
and its worker; it is told not to evaluate code and runs no script a PDF
holds, since the policy has no `'unsafe-eval'`. The policy does not let
WebAssembly be compiled either, so the decoders PDF.js has in
WebAssembly, for JPEG 2000 and JBIG2 images, are left out and their
script versions kept. The character maps and the standard fonts are
kept, so that a PDF that does not embed its fonts, a Japanese one most
often, gives its text for a quote; such a text is drawn with a font of
the human's machine, which for Japanese a Mac has and a bare Linux may
not.

## The viewer's code

Neither the viewer nor PDF.js is kept in the repository. The annone and
pdfjs packages each name a release and the integrity npm publishes for
it, and `go generate` fetches that release, checks it, and puts the files
the page needs where the build embeds them; a build without them fails.
The viewer names the release of PDF.js it is written for, and the pdfjs
package names the same. A new release of either is taken by changing its
two values. How the viewer shows a file and takes a comment is tested
where it is made; isotty's tests in a real browser say whether its page
still works with it: they show a file of each kind under the page's
policy, a PDF with Japanese text among them, have a comment kept, changed
and removed, have a picture written on by hand through a review tool that
stands in for annone's, and fail on any complaint of the browser's, a
policy violation included. They run in CI with Chrome, without its sandbox, which the
runner's Ubuntu keeps from its user namespaces; the browser opens no page
but the test's own.

## Setup

`isotty up` installs `/usr/local/bin/isotty-open` and the `isotty-open`
skill for each configured agent. The host daemon serves `/open` on the
gateway while the VM runs, and `isotty attach` starts the session shell with
`BROWSER=/usr/local/bin/isotty-open`; in tmux it also sets `BROWSER` in the
session environment, for the windows opened later. A click while the
host's daemon cannot reach the VM fails plainly, as `isotty-open` does.

[opeco](OPECO.md) pairs its device through the same path: the QR page it
serves in the VM is one more URL `isotty-open` opens on the host.
