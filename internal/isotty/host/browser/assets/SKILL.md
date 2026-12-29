---
name: isotty-browser
description: Operate a web application the human is logged in to, with Playwright, in a Chrome window on their host, within the sites they named, and take screenshots and recordings of it. Use when a task needs a site that wants a login, such as showing or recording how an application is used as a signed-in user. Never log in to such a site from this VM, and do not ask the human for a password or a cookie.
---

# isotty-browser

The human named sites for this project. For those, you can drive a Chrome
window on their host with Playwright. The window holds their login; this
VM holds none.

```
isotty-browser status     # the origins, where to connect, whether the window is open
```

Connect with Playwright's `connectOverCDP`, and use the context and the
page that are there:

```js
const { chromium } = require('playwright-core');
const browser = await chromium.connectOverCDP('ws://127.0.0.1:__ISOTTY_GATEWAY_PORT__/browser/devtools');
const context = browser.contexts()[0];
const page = context.pages()[0] ?? await context.newPage();
```

`playwright-core` is enough: no browser is installed here, since the
browser is the host's. Install it with `isotty-runtime npm add
playwright-core` if it is missing. `browser.close()` at the end of a
script closes your connection, not the window; the next script finds the
window as it was, login included.

## The window and the login

The window opens on the host when you first connect, empty: go to the
origin your work is at. You cannot log in: the login usually passes
through another site, and outside the origins the window is the human's
alone. Tell the human that
a Chrome window opened on their host and waits for their login, through a
notification if they are not at this session, and wait for the page you
need, for instance with `page.waitForURL` and a long timeout.

The window closes when the human closes it, when they change the origins,
and when this VM stops. A new one starts without a login.

## What is held back

- A move out of the origins that follows what you did fails: a `goto`
  there says so, and after a link or a script that leads out, the tab
  shows Chrome's error page. Go back with a `goto` within the origins. A
  `goto` sent while the error page still loads is interrupted; send it
  again.
- While the tab is outside the origins, your clicks, keys and `goto`s to
  anywhere but the origins are refused. That is the human's part.
- `context.cookies()` and `context.storageState()` are refused: the
  cookies are the login, and it stays on the host. Do not look for
  another way to save or copy a login.

If the human's session expires, the application sends the tab to its
login, which is a move out of the origins after your act, and fails. Tell
the human to log in again in the window.

## What you do there

Within the origins you act as the human: what they can press, you can.
A button that posts, approves, deletes or sends does so in their name.
Do what the task asks and nothing else, and ask before anything that
cannot be undone.

Screenshots (`page.screenshot`) come to this VM as they are, with
whatever the page shows. For a recording, Playwright's own video is not
available over this connection; take Chrome's frames through a CDP
session and make the video here:

```js
const cdp = await context.newCDPSession(page);
cdp.on('Page.screencastFrame', async ({ data, metadata, sessionId }) => {
  // data is a base64 JPEG; metadata.timestamp is when it was drawn
  await cdp.send('Page.screencastFrameAck', { sessionId });
});
await cdp.send('Page.startScreencast', { format: 'jpeg', quality: 80 });
// ... operate the page ...
await cdp.send('Page.stopScreencast');
```

Every move, click, key, text you type, capture and refusal is recorded in
the audit log on the host's behalf.

If a site you need is not among the origins, ask the human to run
`isotty host browser add <origin>` on the host, and `isotty up`.
