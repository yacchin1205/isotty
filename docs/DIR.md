# Directory Design

IsoTTY can let the agent in the VM read directories of the host that are
not the project: notes, another repository, the logs of something that
runs there. They are not synced into the VM; the agent lists and reads
them through a relay in the host gateway, read only, with the answers
filtered on the host as those of Redmine and Gmail are.

## Model

```text
agent in VM --isotty-dir ls|read <name> <path>--> 127.0.0.1:61001/dir ==ssh -R==> host gateway in `isotty daemon` --> the named directory (host user)
              filtered text <--
```

```bash
isotty host dir add notes ~/Documents/notes              # every read waits for your review
isotty host dir add notes ~/Documents/notes --approve    # notes, and no other, without your review
isotty host dir show | remove notes | clear
isotty up
```

## Decisions

* It is a relay as Redmine's and Gmail's are, with their purpose and
  their means ([REDMINE.md](REDMINE.md), [REVIEW.md](REVIEW.md)): what
  enters the VM can leave it, so the answers go through the same filter,
  every read but the status waits for the human's review unless its
  directory is named with `--approve`, a reviewer on the host may pass an
  answer in the human's place, and every answer is recorded. A directory
  is one more place the agent reads the human's text from, not another
  kind of thing.
* An approval is of the directory named with it, and of all that lies in
  it: one named apart, and unapproved, is read without review all the
  same through an approved directory that holds it.
* The human names each directory, and the VM reads it by that name: the
  agent does not learn where it is on the host, and no error tells.
* The names are pinned on the host, as every setting the VM could rewrite
  is: the synced `.isotty/dir.yaml` holds the paths, and one edited in the
  VM to name another place is refused.
* Read only. What the agent writes for the human goes into the project,
  which is synced.
* Only what lies in the named directory is read. A path cannot climb out
  of it, and a link is followed only when what it leads to lies in the
  directory too: a link out of it would hand over what the human did not
  name.
* A file is read as text, in the encodings a mail's attachment is, or as
  the text read from it on the host when it is a PDF or an image; what a
  file is, is told from its content, since a directory gives no content
  type. Other files are refused: the filter reads text, and a file it
  cannot read would pass unfiltered.
* File names go through the filter in a listing. A name the filter
  changed cannot be read by the name the agent gets, which is the price
  of not handing the name over.
* There is no search and no reading of a whole tree at once: each read is
  an answer the human may have to review, and one answer per file keeps
  what they approve the size of what they can read.
