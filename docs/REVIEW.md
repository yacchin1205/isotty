# Review Design

What a filtering relay would hand the VM waits for the human to read it
on the host, with `isotty review`, unless the human approved in advance
what it is read from. While reading, the human can name words to hide, which the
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

* Reviewing is the default, and `--approve` on a relay's `add` turns it
  off for what that `add` names: a Gmail label, a Redmine project, a
  directory, an app. What holds only what the human is at ease with need
  not wait for them.
* An approval is of what was named with it, and of nothing named before
  or after: one that reached further than the command that gave it would
  approve what the human had not thought of, the directory they name the
  week after among them.
* What an `add` says is all that holds of what it names. Named again
  without `--approve`, a thing that was approved is not: a setting that
  stayed from an earlier command would have the human remember what they
  typed then, and the one they forgot is the one that lets reads
  through. So an approval is taken off by naming the thing again, and
  `remove` removes, with no flag that would have it do another thing.
* A setting of an earlier isotty, whose approval was of all at once, is
  read and not heeded: everything waits for the human until they approve
  it by name.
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
* The first read of an answer that waits is refused at once, telling
  the VM to ask the human and read again: the agent is the one who can
  tell the human that something waits, and could not while its read was
  held. The same read again joins the item and is held for up to 10
  minutes, so the human's decision reaches it in one step; after that it
  is told to ask again. A decision reaches one read; reading the same
  after that is judged anew, as the thread may have changed.
* An answer stays before the human for 10 minutes after a read last
  asked for it, as long as a read waits, and is dropped then: one no
  read waits for is not the human's to review, and a later read would
  otherwise join what an earlier one left and be held without having
  been told. A read after that is a first read again.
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
* What the human reads is all of what the VM receives: a review of a
  part would approve the rest unseen, and so would a reviewer's score. A
  Gmail answer is laid out as the VM's command prints it, which prints it
  whole. A Redmine answer is shown as YAML of the whole JSON: the VM's
  command prints some of its fields and the VM gets them all, and a
  layout that picks fields would miss the ones a Redmine adds.
* A line the human approved once is not theirs to read again: the agent
  has it already, and they found no name in it to hide. The lines of each
  answer they approve are kept, as hashes, on the host only, beside the
  words to hide. An answer made of such lines alone passes without the
  human, as a thread read again unchanged does. In an answer that holds
  more, the pager folds them, and with them the lines the answer repeats
  further down, as a reply that quotes the mail it answers does; `o`
  shows them, and so does a search, which is for the whole answer. So
  the human reads all of what the VM receives that they have not read.
* An answer that is before the human already stays theirs to decide,
  also once its lines were approved in another: what `isotty review`
  lists is not handed over behind it, and neither is what they withheld.
  An answer that says nothing waits as well: no one approved it.
* Lines are compared without the quote marks and the indentation before
  them. A quote a mail client wrapped anew is other lines, and is read
  again.
* Only the human's approval makes a line known. What a reviewer let pass
  they never read. What they withheld they may let pass another time,
  with a word hidden. A word hidden since changes the lines that held it,
  which are read again.
* A word added with `:` is hidden at once: the answer is rendered again
  from what the relay fetched, and shown again. The approved answer is
  rendered once more as it is delivered, so the VM gets exactly what the
  human last saw, with every word they hid.
* The words to hide are per project, on the host only, outside the
  synced project: they are the very names that must not reach the VM. A
  word matches wherever it appears, Latin letters in any case, and is
  replaced by `[hidden]`, before the rest of the filter runs.
* An approved answer is recorded as the relay's other reads are, marked
  as reviewed, and one that passed on lines approved before as that. A
  withheld one is recorded with its target only, without its content,
  and the VM is told the human withheld it and not to read it another
  way.
* The pager shows the control characters and the overrides of the
  text's direction as visible characters, and drops what the terminal
  sends of itself instead of reading it as keys: mail is written by
  anyone, and in a raw terminal it could otherwise redraw what the human
  reads, or have the terminal type an approval.

## Reviewers

A model the human runs on the host can look at an answer first, and let
it pass in their place:

```bash
isotty plugin reviewer add local-jev --model llm-qwen3.5-2b --threshold 0.4
isotty plugin reviewer show | remove local-jev | clear
```

Decisions:

* A reviewer judges, and does not filter. A filter that says too much
  takes from the agent words it needed, and the human's review cannot put
  them back, while what it misses the review still catches. For a
  reviewer it is the other way round: what it holds wrongly costs the
  human a look, as before, and only what it passes wrongly reaches the
  VM.
* isotty has the mechanism and the human the judgement: which model
  answers and from which score on they look themselves. isotty knows
  neither the host, nor what a model makes of what this human reads, and
  a number of isotty's own would be one host's, handed to all. So there
  is no default for either, and isotty does not vouch for what a reviewer
  passes.
* There is no mode that only shows scores: a threshold of 0 passes
  nothing, and that is how to see what scores this model gives this
  human's answers on this host before choosing one. The pager shows the
  score and how long it took beside each answer, and the record of an
  answer the human approved carries the score too.
* It is for the host, every project: it stands in for the human, who is
  the same for all of them. What the human approved in advance is not
  asked about.
* local-jev ([amithgc/local-jev](https://github.com/amithgc/local-jev)),
  asked where it listens by default, `http://127.0.0.1:8765`, or at
  `--url`; the answers are sent there, so a URL off the host takes them
  off it. isotty does not install or start it: it is
  the human's to run as their machine allows. `add` asks it one question
  with the model and saves nothing until it answers, and says how long
  the answer took, which every read then waits for.
* The question is isotty's, in English also for text in Japanese, about
  names and contact details, not organizations: an organization's name is often fine to
  pass. A threshold belongs to its question, so making the question the
  human's would have them choose the threshold again.
* The reviewer is shown the answer as the human reads it, with `...`
  in place of each pseudonym; the VM gets the pseudonyms as they are. A
  pseudonym stands where a person's name stood, and in what was measured
  a model scored a real name among pseudonyms lower. They are replaced
  and not cut out, since the text around a cut joins into words that
  were never there. Ids are left as they are: taking them out changed no
  score in what was measured.
* The reviewer is shown what the human has yet to read, with `...` in
  place of each run of lines they approved before or the answer repeats:
  a name the human let pass once is not to hold the answer again, and a
  long thread with a short reply is not to be longer than the model
  reads. A threshold chosen on whole answers may need choosing again.
* What the reviewer cannot judge waits for the human: when it does not
  answer, answers with another model, or cuts short a text longer than
  the model reads, or takes longer than the reviewer's timeout, 30
  seconds unless `--timeout` says otherwise: a reviewer that hangs would
  hold every read with nothing before the human, and how long an answer
  may take depends on the host and the model.
* A read that waits for the human already is not asked about again, so
  a decision under way stays the human's.
