# Google User Design

IsoTTY can keep the human's own Google accounts on the host, signed in
with an OAuth client the human made for themselves, for relays that serve
the VM from one Google service, such as [Gmail](GMAIL.md). The token never
enters the VM.

## Purpose

[GOOGLE.md](GOOGLE.md) gives the agent a service account, whose reach
Google bounds by sharing and roles, so its tokens go into the VM. A
service account cannot reach what is the human's own, such as their
mailbox. The human's own token reaches everything they can open, and
Google has no way to narrow it to one project's share. So it stays on the
host, and each service's relay narrows what the VM gets and filters it.

The sign-in is the same for every service, so it is kept apart from them:
`isotty host google-user` holds the accounts, and each service's command
names the account it uses.

## Decisions

* The OAuth client is the human's own, made once per Google account in
  Google Auth Platform's Personal mode, and given to `login` as the JSON
  Google downloads. IsoTTY ships no client: a published client with
  scopes such as Gmail's would need Google's restricted-scope verification
  and a yearly security assessment, while a Personal mode client needs
  none, shows no unverified-app warning, and its refresh tokens do not
  expire after seven days as a testing External app's do. It worked with
  both a personal Gmail account and a Workspace one. A Workspace
  administrator may still forbid a service's scopes.
* The client is a desktop app, which answers on any port of the loopback,
  so a consent listens on a free port for the one answer, with PKCE and a
  state tying it to the request.
* `login` asks only who the account is (`openid email`), and reads the
  address from the ID token. A service asks for its own scopes the first
  time a project pins it, adding to what was granted before
  (`include_granted_scopes`), so the account grants only what some project
  uses. The added consent must come from the same account.
* Accounts are kept per address, in `~/.isotty/google-user/`, with the
  scopes Google says the consent covers, so a service knows without a
  call whether it must ask.
* This is a separate command from `isotty host google`, whose tokens go
  into the VM: the two must not be mistaken for each other.
* `logout` revokes the consent at Google before forgetting it, so that the
  token stops working everywhere, for every service, not only on this host.
