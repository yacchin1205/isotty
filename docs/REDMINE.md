# Redmine Design

The agent in the VM reads the pinned Redmine projects through a relay in
the host gateway, read only, with the answers filtered on the host.

## Purpose

What enters the VM can leave it, through the transcript, what the AI
provider receives, and what the agent writes, and the agent can act on
it. The agent needs the issues to work, but not who the people are, only
how to tell them apart, and not the secrets someone pasted into a note.
So people are given pseudonyms or hidden, and contact details and
secrets are hidden.

No filter of free text finds everything. What to catch is the human's
choice, and every answer is recorded so that a human can find later what
got through.

## Decisions

* What the filter hides: names, contact details (e-mail addresses and
  phone numbers), secrets, and where a machine is and what it is called
  (IPv4 addresses and domain names). Addresses, dates of birth, account
  numbers and the like are not its concern.
* Secrets, addresses and domain names are found by gitleaks: its default
  rules, isotty's two for IPv4 addresses and domain names, and the rules
  of the host's own `~/.isotty/gitleaks.toml` when that file is there,
  where a human adds what their work calls a secret. A file that does not
  parse stops the relay: without its rules the filter would pass what the
  human meant it to hide. The same filter serves Gmail and the
  directories of the host ([GMAIL.md](GMAIL.md), [DIR.md](DIR.md)).
* A domain name is hidden in a link as well, so a link in an answer
  cannot be followed from the VM. What a mail or an issue links to is
  then not the agent's to open, which is as intended for what the human
  did not hand over.
* An address or a name right after an ANSI colour sequence is found too:
  in a log, the sequence stands where a word boundary would.
* Names in text are not looked up in a dictionary of the project's
  members and the people seen so far: what such a dictionary holds
  depends on what was read before, so the same text would come out
  differently and a miss could not be reproduced.
* Names in text are hidden, not given pseudonyms: they cannot be tied to
  a user id, and a pseudonym of their own would read as someone else.
* No language model judges whether a word is a name: given context, it
  called most words that are not names names as well, and the human
  judged it of no use for telling them apart.
* Every read but the status waits for the human's review unless its
  Redmine project is pinned with `--approve`, which is of that project
  alone (see [REVIEW.md](REVIEW.md)): the filter misses names the human
  can tell at a glance. An issue is read by its number, and goes by the
  project it is in.
* What the answer does not show to be personal passes as it is, the
  values of a user-type custom field (user ids) among them: the filter
  cannot know it.
* The record carries what the VM received and where it was changed, never
  what was there before: a copy of the original would be a serious
  problem, and the place in the Redmine is enough to look it up.

The record is the VM's own account, as the rest of the VM event log is
(see [AUDIT.md](AUDIT.md)).
