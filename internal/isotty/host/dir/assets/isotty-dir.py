#!/usr/bin/python3
"""Read the directories of the host that the human named for this project,
through the IsoTTY relay.

The relay runs in the host's isotty daemon and is reachable only while
the host is awake and online. It lists and reads what lies in the
directories pinned in .isotty/dir.yaml, read only; nothing of them is in
this VM. What comes back is filtered on the host: names, e-mail addresses,
phone numbers, secrets, IP addresses and domain names in the text are
[name], [email], [phone], [secret], [ip] and [domain], and the words the
human hid are [hidden]. The filter misses some. A PDF or an image comes as
the text read from it. Unless the project approved its reads in advance,
the human reviews every answer but the status on the host before it comes
back.
"""
import argparse
import json
import sys
import urllib.error
import urllib.parse
import urllib.request

RELAY = 'http://127.0.0.1:__ISOTTY_GATEWAY_PORT__/dir'

UNREACHABLE = (
    'isotty-dir: the relay at {relay} is not reachable ({reason}). '
    'The host is asleep or offline, or its isotty daemon is not running; nothing is queued. '
    'Retry once the host is back, and tell the human.'
)

# A read may wait this long on the host for the human's review.
REVIEW_WAIT = 600


def api(path, params=None, raw=False):
    url = RELAY + path
    if params:
        url += '?' + urllib.parse.urlencode(params)
    try:
        with urllib.request.urlopen(urllib.request.Request(url), timeout=REVIEW_WAIT + 60) as res:
            content = res.read()
    except urllib.error.HTTPError as e:
        raise SystemExit('isotty-dir: ' + describe_http_error(e))
    except urllib.error.URLError as e:
        raise SystemExit(UNREACHABLE.format(relay=RELAY, reason=e.reason))
    if raw:
        return content
    return json.loads(content)


def describe_http_error(e):
    content = e.read()
    if e.headers.get_content_type() == 'application/json':
        error = json.loads(content).get('error')
        if isinstance(error, str):
            return error
    return f"HTTP {e.code}: {content.decode(errors='replace').strip()}"


def cmd_status(_args):
    status = api('/status')
    print('directories:')
    for name in status['dirs']:
        print(f'  {name}')
    if status['review']:
        print('review: every read waits until the human approves it in `isotty review` on the host')
    else:
        print('review: none')


def cmd_ls(args):
    answer = api('/' + urllib.parse.quote(args.name, safe='') + '/list', {'path': args.path})
    if args.json:
        json.dump(answer, sys.stdout, ensure_ascii=False, indent=2)
        print()
        return
    for entry in answer['entries']:
        mark = {'dir': '/', 'link': '@'}.get(entry['type'], '')
        print(f"{entry['size']:>12}  {entry['name']}{mark}")


def cmd_read(args):
    sys.stdout.buffer.write(api('/' + urllib.parse.quote(args.name, safe='') + '/file', {'path': args.path}, raw=True))


def main():
    parser = argparse.ArgumentParser(prog='isotty-dir', description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    sub = parser.add_subparsers(dest='command', required=True)
    sub.add_parser('status', help='the directories named for this project, and whether reads wait for review').set_defaults(func=cmd_status)
    p = sub.add_parser('ls', help='list a directory: sizes and names, / after a directory, @ after a link')
    p.add_argument('name', help='a name `isotty-dir status` lists')
    p.add_argument('path', nargs='?', default='', help='a path in it; its top when omitted')
    p.add_argument('--json', action='store_true', help='print the answer as JSON')
    p.set_defaults(func=cmd_ls)
    p = sub.add_parser('read', help='print the text of a file: a text file as it is, a PDF or an image as the text read from it')
    p.add_argument('name', help='a name `isotty-dir status` lists')
    p.add_argument('path', help='the path of the file in it')
    p.set_defaults(func=cmd_read)
    args = parser.parse_args()
    args.func(args)


if __name__ == '__main__':
    main()
