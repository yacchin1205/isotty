# Review Design

What a filtering relay would hand the VM waits for the human to read it
on the host, with `isotty review`, unless the project approved its reads
in advance. While reading, the human can name words to hide, which the
filter missed. The Gmail and Redmine relays use it. A forward the
agent asks for waits there too, and the human gives the port on the host
as they approve it (see [Forward design](FORWARD.md#requests-from-the-agent)):
one place on the host holds what waits for the human.

## Purpose

The filter cannot catch every name: a surname the tokenizer takes for a
common noun, names in katakana or Latin letters, a signature in a form
it has not seen. Once an answer reaches the VM, it is in the agent's
context and cannot be taken back. Mail in particular comes from people
outside, and the human is the only one who can tell a name the filter
missed. So the human reads first, and a word they catch is hidden from
then on, in this answer and every later one.

## Decisions

* Reviewing is the default, and `isotty host gmail add --approve` or
  `isotty host redmine add --approve` turns it off for a project: a
  project whose labels or Redmine projects hold only what the human is at
  ease with need not wait for them.
* The reads wait: in Gmail `list`, `view` and `attachment get`, in
  Redmine every read but `status`, the lists too, since a subject or a
  title can hold a name. `status` holds only what the human pinned, and
  the words they hid are hidden there all the same. A draft is not
  reviewed: the human reads it in Gmail before sending it anyway, and its
  record already holds what the VM wrote.
* Each read is reviewed on its own, also when one command of the VM's
  client reads several times, as Redmine's `issue related` does: the
  relay sees reads, not commands, and gathering them would have it know
  the client's commands.
* The relay holds the VM's request open for up to 10 minutes, so that a
  human at the host answers it in one step. After that the VM is told to
  ask the human, and the same read again joins the item still waiting,
  so a decision taken in between reaches it. A decision reaches one read;
  reading the same again waits again, as the thread may have changed.
* The queue is in the daemon's memory, one per project, and outlives the
  gateway's reloads. A daemon restart loses it, which costs the VM only a
  read again.
* `isotty review` talks to the daemon over its control socket, as
  `daemon status` does, and opens what waits for the project it is run
  in only, oldest first.
* The pager is the human's terminal in raw mode, with less's keys for
  moving and searching. What the filter replaced is shown in reverse
  video, so that the human sees what it caught and reads the rest for
  what it did not.
* The answer is shown laid out as the VM's command prints it, not as
  JSON, so the human reads what the agent will read.
* A word added with `:` is hidden at once: the answer is rendered again
  from what the relay fetched, and shown again. The approved answer is
  rendered once more as it is delivered, so the VM gets exactly what the
  human last saw, with every word they hid.
* The words to hide are per project, on the host only, outside the
  synced project: they are the very names that must not reach the VM. A
  word matches wherever it appears, Latin letters in any case, and is
  replaced by `[hidden]`, before the rest of the filter runs.
* An approved answer is recorded as the relay's other reads are, marked
  as reviewed. A withheld one is recorded with its target only, without
  its content, and the VM is told the human withheld it and not to read
  it another way.
* The pager shows the control characters and the overrides of the
  text's direction as visible characters, and drops what the terminal
  sends of itself instead of reading it as keys: mail is written by
  anyone, and in a raw terminal it could otherwise redraw what the human
  reads, or have the terminal type an approval.
