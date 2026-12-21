#!/usr/bin/python3
"""Tell about the Chrome window on the host that Playwright in this VM can
drive: the origins the human named, where to connect, and whether the
window is open.

The window holds the human's login; this VM holds none. Connect Playwright
to ENDPOINT with chromium.connectOverCDP. The relay runs in the host's
isotty daemon and is reachable only while the host is awake and online.
"""
import argparse
import json
import urllib.error
import urllib.request

RELAY = 'http://127.0.0.1:__ISOTTY_GATEWAY_PORT__/browser'
ENDPOINT = 'ws://127.0.0.1:__ISOTTY_GATEWAY_PORT__/browser/devtools'

UNREACHABLE = (
    'isotty-browser: the relay at {relay} is not reachable ({reason}). '
    'The host is asleep or offline, or its isotty daemon is not running. '
    'Retry once the host is back, and tell the human.'
)


def cmd_status(_args):
    try:
        with urllib.request.urlopen(RELAY + '/status', timeout=30) as res:
            status = json.load(res)
    except urllib.error.HTTPError as e:
        raise SystemExit(f"isotty-browser: HTTP {e.code}: {e.read().decode(errors='replace').strip()}")
    except urllib.error.URLError as e:
        raise SystemExit(UNREACHABLE.format(relay=RELAY, reason=e.reason))
    print('origins:')
    for origin in status['origins']:
        print('  ' + origin)
    print('connect: ' + ENDPOINT)
    print('window: ' + ('open' if status['window'] else 'not open; it opens when Playwright connects'))


def main():
    parser = argparse.ArgumentParser(prog='isotty-browser', description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    sub = parser.add_subparsers(dest='command', required=True)
    sub.add_parser('status', help='the origins, where to connect and whether the window is open').set_defaults(func=cmd_status)
    args = parser.parse_args()
    args.func(args)


if __name__ == '__main__':
    main()
