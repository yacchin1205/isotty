#!/usr/bin/python3
"""Read and write ep_weave pads through the IsoTTY gateway.

The gateway runs in the host's isotty daemon and is reachable only while
the host is awake and online. Writes are not queued: a failed write did not
happen.
"""
import argparse
import json
import sys

GATEWAY = 'http://127.0.0.1:__ISOTTY_GATEWAY_PORT__/epweave'
NAME = 'isotty-notes'
HOST = 'the ep_weave gateway at ' + GATEWAY
KEEP = 'Keep the note as a Markdown file under /workspace, retry once the host is back, and tell the human.'

# __ISOTTY_CLIENT__


def call(method, path, params=None, body=None):
    return ask(method, GATEWAY + path, params=params, body=body, timeout=120)


def cmd_status(args):
    status = call('GET', '/status')
    print(f"ep_weave is reachable through the isotty gateway; writable title prefixes: {', '.join(status['prefixes'])}")
    print(f"pad URLs such as {status['url']}/p/<id> are for humans on the host; this VM cannot open them")


def cmd_search(args):
    for d in call('GET', '/search', {'q': args.query, 'rows': args.rows})['docs']:
        print(f"{d['id']}\t{d['title']}")


def cmd_read(args):
    result = call('GET', '/read', {'title': args.title, 'format': 'html' if args.html else 'text'})
    print(f"# pad {result['pad_id']} rev {result['revisions']}", file=sys.stderr)
    print(result['content'])


def report_write(result):
    print(f"# pad {result['pad_id']} rev {result['revisions']}", file=sys.stderr)
    print(result['url'])


def cmd_create(args):
    body = {'title': args.title, 'markdown': sys.stdin.read(), 'tags': args.tags or ''}
    report_write(call('POST', '/create', body=body))


def cmd_changes(args):
    params = {'title': args.title, 'since': args.since, 'format': 'html' if args.html else 'text'}
    result = call('GET', '/changes', params)
    if result['from_rev'] >= result['to_rev']:
        print(f"# pad {result['pad_id']}: no changes since rev {args.since} (current {result['to_rev']})", file=sys.stderr)
        return
    authors = ', '.join(sorted(result['authors'].values()))
    print(f"# pad {result['pad_id']} rev {result['from_rev']} -> {result['to_rev']}; authors: {authors}", file=sys.stderr)
    if args.html:
        print(result['html'])
    else:
        print('\n'.join(result['added_lines']))


def cmd_news(args):
    print(json.dumps(call('POST', '/news', body={'state': json.load(sys.stdin)})))


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    sub = parser.add_subparsers(dest='command', required=True)
    p = sub.add_parser('status', help='check that the gateway is reachable and show the writable prefixes')
    p.set_defaults(func=cmd_status)
    p = sub.add_parser('search', help='search the pads under the prefixes (ep_search query syntax, e.g. hash:"#tag" or title:foo*)')
    p.add_argument('query')
    p.add_argument('--rows', type=int, default=20)
    p.set_defaults(func=cmd_search)
    p = sub.add_parser('read', help='print a pad by title')
    p.add_argument('title')
    p.add_argument('--html', action='store_true')
    p.set_defaults(func=cmd_read)
    p = sub.add_parser('create', help='create a pad from markdown on stdin')
    p.add_argument('title')
    p.add_argument('--tags', help='hashtags for the last line, e.g. "#isotty #worklog"')
    p.set_defaults(func=cmd_create)
    p = sub.add_parser('changes', help='show the lines added since a revision, with authors')
    p.add_argument('title')
    p.add_argument('--since', type=int, required=True)
    p.add_argument('--html', action='store_true', help='print the full diff HTML instead of the added lines')
    p.set_defaults(func=cmd_changes)
    p = sub.add_parser('news', help='for isotty-idle: the pads others wrote on since the state given as JSON on stdin, and the state to ask with next')
    p.set_defaults(func=cmd_news)
    args = parser.parse_args()
    args.func(args)


if __name__ == '__main__':
    run_main(main)
