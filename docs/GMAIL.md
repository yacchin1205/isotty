# Gmail Design

The agent in the VM reads the Gmail threads under the labels the human
pinned, and writes reply drafts there when the human allows it, through a
relay in the host gateway, with the answers filtered on the host as the
[Redmine](REDMINE.md) relay's are.

## Purpose

A mailbox holds what must not reach the agent: password resets, one-time
codes, other people's business. Gmail's read scope covers the whole
mailbox, and Google has nothing narrower. So the token stays on the host,
and the relay narrows what the VM may read to the labels the human chose,
which the human already knows how to fill by hand or with Gmail's filters.

Mail is also written by people outside, to whom the agent owes nothing,
and the people in it are the human's correspondents. So it passes the
same filter as Redmine's: people get pseudonyms, contact details and
secrets are hidden, and every answer is recorded.

## Decisions

* The account is one the human logged in with `isotty host google-user
  login` (see [GOOGLE_USER.md](GOOGLE_USER.md)). `add` asks for Gmail's
  scopes on top of it the first time, so an account used for other
  services never grants Gmail unless a project pins it.
* The scopes are `gmail.readonly` and `gmail.compose`, the latter for
  reply drafts. `gmail.compose` can also send at Google, but the relay
  offers only the draft, and the token never leaves the host, so the
  human is the one who sends.
* Drafts are allowed per label with `add --draft`: a project may only
  need to read, and a label that takes drafts says nothing of another
  pinned beside it. A thread takes a draft when every pinned label its
  messages carry does, as a thread waits for no review when each is
  approved. `--draft` is of the labels the `add` names, and pinning a
  label again without it takes it off, as with `--approve` (see
  [REVIEW.md](REVIEW.md)).
* A draft replies to the latest message in the thread from someone other
  than the human, to its Reply-To or else its From, in the same thread
  with In-Reply-To and References. The VM gives the body only, so it
  needs no address and cannot write to anyone the thread does not name.
  Only the sender is addressed, not everyone in Cc: widening a reply is
  for the human to do in Gmail.
* The body goes into the draft as the VM wrote it, and no name is put
  back for a pseudonym. A name put back would sit in the thread, where
  the VM reads it again unfiltered when the filter does not know it; the
  human, who reads the draft before sending it anyway, fills names in.
* A draft is recorded before it is written, with the body as the VM wrote
  it, so that no write goes unaccounted.
* `add` asks Gmail for the account's address and the labels, and pins
  nothing when that fails: the consent passes without the Gmail API
  enabled in the client's project, and every read would then fail. The
  failure names the page that enables it.
* A project pins one account or several, since one piece of work may reach
  the human at a personal and a Workspace address. Each has its own
  labels, and each label its own say on drafts and on review: what the
  human is at ease with in one says nothing of another.
* With several accounts a read names the one it is of, and reaches that one
  alone. A thread's id is its mailbox's own, so it says nothing without the
  account, and a list merged over mailboxes would have what was approved in
  one account wait for the review of another. With one account it need not
  be named.
* The VM names an account by its address, and `status` tells it the
  addresses, which the synced `.isotty/gmail.yaml` holds in the VM anyway.
* A pinned account that is logged out, or whose consent does not cover
  Gmail, is left unserved and named in `isotty daemon status`; the other
  accounts and the rest of the gateway, sync included, stay up. Logging out
  is an ordinary step, and must not take the project's other services with
  it.
* Every read waits for the human's review unless a label is pinned with
  `--approve`, which is of that label alone (see [REVIEW.md](REVIEW.md)):
  mail comes from people outside, and the filter misses names the human
  can tell at a glance. A thread waits for no review when every pinned
  label its messages carry is approved, and a list when none of its
  threads waits: a thread under an approved label and another waits, as
  the human said of the other, and so does a list that holds it.
* A count is the one read that does not wait: it tells of the threads a
  list would show their ids, the date of each one's latest message and
  its number of messages, and nothing a mail says. An agent that looks
  for new mail on a schedule runs when the human is not there to review,
  and a check that only waits tells it nothing. The count takes Gmail's
  search as the list does, so it also tells whether some mail matches a
  search, and a series of searches tells more: that is accepted, since
  IsoTTY trusts the agent, and the review is there for what the filter
  misses in a mail's text, which a count does not carry. It is recorded
  like every other answer.
* An access token Gmail refuses is dropped and a new one asked for once:
  Google refuses a revoked consent's tokens at once, long before they
  expire, and only the new token's refusal says why.
* The labels are pinned by name, as the human sees them, and found by id
  when the relay first needs them. The list asks Gmail with the label's id
  as `labelIds`, which Gmail applies itself, so a search the VM passes can
  narrow the list but not reach beyond the label.
* A thread is shown whole when one of its messages carries a pinned label:
  Gmail labels messages, and the human's own replies carry none, but a
  reply cannot be written without them. A thread with none is refused,
  attachments included.
* Every address is a pseudonym keyed with the project's salt, the same in
  every account, `Me` for any of the pinned accounts' own: a thread in one
  may hold what the human wrote from another, and a reply must not go to
  themselves. So the agent can tell who wrote what and whether the human
  already replied. Display names are dropped, not filtered: the address
  is the person, and the name is what the filter would hide.
* The body is the text part, or the HTML part with its tags dropped when
  there is none. Gmail hands a message's text parts over in UTF-8, whatever
  charset they declare, so they are read as UTF-8 and refused when they are
  not: decoded the wrong way, names pass the filter as mojibake.
  Attachments come as they were sent, and are decoded by the charset they
  declare, refused when a byte does not decode, as Redmine's text
  attachments are.
* Attachments are named by part id, since Gmail's attachment ids change
  from one read to the next. Text, PDF and image attachments pass as their
  text, as Redmine's do; the file itself never does.

The record is the VM's own account, as the Redmine relay's is (see
[AUDIT.md](AUDIT.md)).
