# DNS Design

IsoTTY can let the agent in the VM create, change and delete DNS records at
the names the human pinned, in Cloud DNS or in Route 53, through a relay in
the host gateway that uses the host's login there: gcloud's, or the aws
CLI's.

## Problem

A test deployment needs a hostname: an A record for the service, a TXT
record for a validation. The agent in the VM can run `gcloud dns` only with
a credential, and the credential at hand, the human's `gcloud auth login`,
reaches every record of the zone and every project the human can touch. The
zone is shared with other uses, so a mistake is not contained, and the audit
log shows the command line, not what the records were before and after.
When the deployment is gone, the human has to remember which records it
left.

Cloud DNS can restrict a credential to a zone, not to names inside it, so
the agreement has to be enforced by IsoTTY.

Route 53 can: an IAM policy can limit `ChangeResourceRecordSets` to record
names, and a role so limited, handed to the VM by the [AWS relay](AWS.md),
would keep a mistake under the names. It is served by this relay all the
same. Route 53 cannot limit what is listed to names, so such a role shows
the VM the whole zone; CloudTrail has the request and not what the record
was before; nothing notes what the VM created; and the human would write
the policy, and the agent Route 53's change batches, where both write a
name and a record for Cloud DNS.

## Model

```text
agent in VM --isotty-dns--> 127.0.0.1:61001/dns ==ssh -R==> host gateway in `isotty daemon` --> Cloud DNS or Route 53
```

* The relay is one service of the host gateway, mounted under `/dns`.
* For Cloud DNS, the host calls the API with the token of its active
  gcloud account (`gcloud auth print-access-token`), renewed before
  gcloud's hour runs out. For Route 53, it runs its `aws` CLI
  (`aws route53 ...`) under the profile kept for the project, the CLI's
  default when none is: the CLI rather than an SDK, as in the AWS relay,
  so the human's profiles, SSO among them, work as in their shell. No key
  is imported and no credential enters the VM.
* The agreement is a list of record names per managed zone. A pinned name
  covers itself and every name under it, wildcard labels included, so
  `*.app.lab.example.org` is under `lab.example.org`. A request outside
  it is refused before any credential is used, with the agreement in the
  answer. The record type is part of the ask, not of the agreement, as a
  function is in the Apps Script relay: a mistake stays under the name
  whatever the type, and the audit log carries the type.
* `list` returns only the records under the pinned names; the rest of the
  zone is not shown to the VM.
* `set` creates a record or replaces the one with the same name and type,
  as one change that deletes the old record set and adds the new one,
  which both providers apply whole or not at all. `delete` removes the
  record set.
* The records are the ones both providers have: a name, a type, a TTL and
  values. Route 53's own kinds, an alias to an AWS resource and the
  records of a routing policy, of which a name and type can have several,
  are listed as what they are, and a `set` or `delete` at their name and
  type is refused: a replacement would turn them into an ordinary record,
  and which of several is meant the VM's ask does not say.

## Config

Project config, synced with the rest of `.isotty/`:

```text
./.isotty/dns.yaml
```

```yaml
provider: clouddns
zones:
  - project: example-project
    managed_zone: test-zone
    names:
      - lab.example.org
```

```bash
isotty host dns add --project example-project --name lab.example.org
isotty host dns show
isotty host dns remove --name lab.example.org
```

For Route 53:

```yaml
provider: route53
zones:
  - hosted_zone: Z0123456789ABC
    names:
      - lab.example.org
```

```bash
isotty host dns add --provider route53 --name lab.example.org [--profile work]
```

`add` lists the zones with the host login, the project's managed zones or
the account's hosted zones, and pins each name in the zone that serves it,
the one whose domain is the longest suffix of the name. A project or an
account the login cannot reach, or a name no zone serves, is refused on
the host. When two zones serve the same domain, a public and a private
one, `--managed-zone` or `--hosted-zone` names the one meant. The provider
is one per project, `clouddns` when `add` names none; a project whose
zones span providers is not something IsoTTY sets out to serve, and `add`
for the other provider is refused while names are pinned.

The aws profile is not in the synced file: it names a credential of this
host, as the AWS relay's does, and is kept beside the pin
(`~/.isotty/projects/<project-hash>.dns-host.yaml`) from the `add` that
named it. A hosted zone is pinned by its id, which is one zone in all of
AWS, so the pin does not name the account. The identity needs
`route53:ListHostedZones`, and `route53:ListResourceRecordSets` and
`route53:ChangeResourceRecordSets` on the zones.

### Pin

`.isotty/` is synced two-way with `/workspace`, so an agent in the VM could
rewrite `dns.yaml` and widen its names. `isotty host dns add` and `remove`
therefore also record the accepted agreement on the host:

```text
~/.isotty/projects/<project-hash>.dns.yaml
```

`up` compares the synced file with the pin and refuses to continue when
they differ or when no pin exists. While the VM runs, the daemon does not
serve the relay when they differ, and `isotty daemon status` says so.
Accepting a change means running `isotty host dns add` or `remove` on the
host again.

## VM Side

`isotty up` installs, on every run:

* `/usr/local/bin/isotty-dns`, a Python client with `status`, `list`,
  `set` and `delete`
* the sshd keepalive the other gateway services rely on
* the `isotty-dns` skill for each agent in `agent.yaml`

## Audit

Every change the VM asked for is recorded in the VM event log
(`/var/log/isotty/events.jsonl`) as `dns-set` or `dns-delete`, with the
zone, the name, the type, the record's values before and after (`<ttl>
<data>...`, empty when the record did not exist) and the result: the
change's status from the provider, its refusal, or `refused` for a
request outside the agreement, which is recorded too.

## Cleanup

Every record the VM created, as opposed to replaced, is noted on the host:

```text
~/.isotty/projects/<project-hash>.dns-records.yaml
```

`isotty host dns show` reads those names back from the zones and lists the
ones that still exist, so a record the human removed by hand is not
reported. `isotty down` prints the same list as a warning; whether they go
is the human's decision, and the note outlives the environment so `show`
still answers after `down`.

## Lifecycle

The relay is up while the VM runs and the host's daemon can reach it, like
the other services. Nothing is queued: a change either reached the
provider while the host was there, or the client failed within seconds and
says so.

## Security Posture

* the host's login at the provider never leaves the host; the VM sees an
  HTTP endpoint that accepts four operations
* the VM can change only records under the pinned names, and sees only
  those
* the pin is on the host; the synced copy cannot widen it
* every change carries its before and after in the audit log, and every
  record the VM created is on a list the human can check
* the provider enforces nothing of this: the login is as wide as the
  human's; the agreement is IsoTTY's
