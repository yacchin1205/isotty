#!/usr/bin/python3
"""Read the project's Gmail threads through the IsoTTY relay.

The relay runs in the host's isotty daemon and is reachable only while
the host is awake and online. It reads the threads under the labels pinned
in .isotty/gmail.yaml with the human's consent kept on the host; this VM
holds none. The human may pin several accounts; --account then says which
one a command reads, and a thread's id is its account's own. What comes back is filtered on the host: every address is a
pseudonym (Me for those of the pinned accounts, the human's own, otherwise Person- and six hex digits,
the same for the same address), and names, e-mail addresses, phone
numbers, secrets, IP addresses and domain names in the text are [name],
[email], [phone], [secret], [ip] and [domain]. The filter misses some.
"""
import argparse
import json
import os
import sys
import urllib.error
import urllib.parse
import urllib.request

RELAY = 'http://127.0.0.1:__ISOTTY_GATEWAY_PORT__/gmail'

UNREACHABLE = (
    'isotty-gmail: the Gmail relay at {relay} is not reachable ({reason}). '
    'The host is asleep or offline, or its isotty daemon is not running; nothing is queued. '
    'Retry once the host is back, and tell the human.'
)


# A read may wait this long on the host for the human's review.
REVIEW_WAIT = 600


def api(path, params=None, raw=False, body=None):
    url = RELAY + path
    if params:
        url += '?' + urllib.parse.urlencode({k: v for k, v in params.items() if v is not None}, safe='@')
    request = urllib.request.Request(url)
    if body is not None:
        request = urllib.request.Request(url, data=json.dumps(body).encode(), method='POST',
                                         headers={'Content-Type': 'application/json'})
    try:
        with urllib.request.urlopen(request, timeout=REVIEW_WAIT + 60) as res:
            content = res.read()
    except urllib.error.HTTPError as e:
        raise SystemExit('isotty-gmail: ' + describe_http_error(e))
    except urllib.error.URLError as e:
        raise SystemExit(UNREACHABLE.format(relay=RELAY, reason=e.reason))
    if raw:
        return content
    return json.loads(content)


def describe_http_error(e):
    content = e.read()
    if e.code == 404 and e.headers.get_content_type() != 'application/json':
        return ('the host does not serve Gmail now, for instance because the account was logged out; '
                'ask the human to look at `isotty daemon status` on the host')
    if e.headers.get_content_type() == 'application/json':
        error = json.loads(content).get('error')
        if isinstance(error, str):
            return error
    return f"HTTP {e.code}: {content.decode(errors='replace').strip()}"


def dump(value):
    json.dump(value, sys.stdout, ensure_ascii=False, indent=1)
    print()


def cmd_status(args):
    for account in api('/status')['accounts']:
        print(f"account: {account['account']}")
        if 'error' in account:
            print(f"  not served now: {account['error']}")
            continue
        print('  labels:')
        for label in account['labels']:
            print(f"    {label}")
        print(f"  drafts: {'allowed' if account['draft'] else 'not allowed'}")
        if account['review']:
            print('  review: every read waits until the human approves it in `isotty review` on the host')
        else:
            print('  review: none')


def read_thread(args):
    return api(f"/threads/{urllib.parse.quote(args.thread, safe='')}", {'account': args.account})


def cmd_list(args):
    answer = api('/threads', {'account': args.account, 'label': args.label, 'q': args.query, 'limit': args.limit, 'page': args.page})
    if args.json:
        dump(answer)
        return
    print('| thread | date | from | messages | labels | subject |')
    print('|---|---|---|---|---|---|')
    for t in answer['threads']:
        subject = t.get('subject', '').replace('|', '\\|')
        print(f"| {t['id']} | {t.get('date', '')} | {', '.join(t.get('from') or [])} | {t['messages']} | "
              f"{', '.join(t.get('labels') or [])} | {subject} |")
    if answer.get('next_page'):
        print(f"\nmore: --page {answer['next_page']}")


def cmd_count(args):
    answer = api('/count', {'account': args.account, 'label': args.label, 'q': args.query, 'limit': args.limit, 'page': args.page})
    if args.json:
        dump(answer)
        return
    threads = answer['threads']
    print(f"{len(threads)} threads, {sum(t['messages'] for t in threads)} messages")
    print('| thread | date | messages |')
    print('|---|---|---|')
    for t in threads:
        print(f"| {t['id']} | {t.get('date', '')} | {t['messages']} |")
    if answer.get('next_page'):
        print(f"\nmore: --page {answer['next_page']}")


def cmd_view(args):
    thread = read_thread(args)
    if args.json:
        dump(thread)
        return
    for m in thread['messages']:
        print(f"## {m['subject']}")
        print(f"message: {m['id']}")
        print(f"date: {m['date']}")
        print(f"from: {', '.join(m['from'])}")
        if m.get('to'):
            print(f"to: {', '.join(m['to'])}")
        if m.get('cc'):
            print(f"cc: {', '.join(m['cc'])}")
        if m.get('labels'):
            print(f"labels: {', '.join(m['labels'])}")
        for a in m.get('attachments') or []:
            print(f"attachment: part {a['part']}\t{a['mime_type']}\t{a['size']} bytes\t{a['filename']}")
        print()
        print(m['body'])
        print()


def cmd_attachment_get(args):
    thread = read_thread(args)
    message = next((m for m in thread['messages'] if m['id'] == args.message), None)
    if message is None:
        raise SystemExit(f"isotty-gmail: message {args.message} is not in thread {args.thread}")
    found = next((a for a in message.get('attachments') or [] if a['part'] == args.part), None)
    if found is None:
        raise SystemExit(f"isotty-gmail: message {args.message} has no attachment at part {args.part}")
    content = api(f"/threads/{urllib.parse.quote(args.thread, safe='')}/messages/"
                  f"{urllib.parse.quote(args.message, safe='')}/parts/{urllib.parse.quote(args.part, safe='')}", {'account': args.account}, raw=True)
    extracted = not (found['mime_type'].startswith('text/') or found['mime_type'] == 'application/json')
    name = os.path.basename(found['filename']) or f"part-{args.part}"
    out = args.out or (name + '.txt' if extracted else name)
    with open(out, 'wb') as f:
        f.write(content)
    print(f"{out}: {len(content)} bytes" + (' (the text read on the host)' if extracted else ''))


def cmd_draft(args):
    if args.body_file == '-':
        body = sys.stdin.read()
    else:
        with open(args.body_file, encoding='utf-8') as f:
            body = f.read()
    answer = api(f"/threads/{urllib.parse.quote(args.thread, safe='')}/drafts", {'account': args.account}, body={'body': body})
    print(f"draft {answer['draft']} written, to {answer['to']}, subject: {answer['subject']}")
    print('It is not sent; the human reads it in Gmail and sends it.')


def main():
    parser = argparse.ArgumentParser(prog='isotty-gmail', description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    sub = parser.add_subparsers(dest='command', required=True)
    sub.add_parser('status', help='the pinned accounts and their labels').set_defaults(func=cmd_status)

    account = argparse.ArgumentParser(add_help=False)
    account.add_argument('--account', help='the address of the account to read; needed when several are pinned')

    found = argparse.ArgumentParser(add_help=False)
    found.add_argument('--label', help='one of the pinned labels (default: all of them)')
    found.add_argument('--query', help="Gmail's search, such as 'is:unread newer_than:7d'")
    found.add_argument('--limit', type=int, help='at most this many (default 20, at most 100)')
    found.add_argument('--page', help='the next page the command printed (needs --label)')
    found.add_argument('--json', action='store_true')
    p = sub.add_parser('list', parents=[account, found], help='threads under the pinned labels, newest first')
    p.set_defaults(func=cmd_list)
    p = sub.add_parser('count', parents=[account, found], help='how many threads and messages a list would show and when each thread last got one, without waiting for a review')
    p.set_defaults(func=cmd_count)

    p = sub.add_parser('view', parents=[account], help='every message of a thread')
    p.add_argument('thread')
    p.add_argument('--json', action='store_true')
    p.set_defaults(func=cmd_view)

    p = sub.add_parser('draft', parents=[account], help='write a reply draft in a thread, to the latest message from someone else')
    p.add_argument('thread')
    p.add_argument('--body-file', required=True, help="the reply's text in UTF-8, or - for stdin")
    p.set_defaults(func=cmd_draft)

    attachment = sub.add_parser('attachment', help='attachments').add_subparsers(dest='attachment_command', required=True)
    p = attachment.add_parser('get', parents=[account], help='the text of an attachment a thread lists')
    p.add_argument('thread')
    p.add_argument('message')
    p.add_argument('part')
    p.add_argument('--out', help='where to write it (default: its file name in the current directory, with .txt added for a PDF or an image)')
    p.set_defaults(func=cmd_attachment_get)

    args = parser.parse_args()
    args.func(args)


if __name__ == '__main__':
    main()
