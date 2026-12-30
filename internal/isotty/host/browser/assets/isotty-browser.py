#!/usr/bin/python3
"""Tell about the Chrome window on the host that Playwright in this VM can
drive: the origins the human named, where to connect, and whether the
window is open.

The window holds the human's login; this VM holds none. Connect Playwright
to ENDPOINT with chromium.connectOverCDP. The relay runs in the host's
isotty daemon and is reachable only while the host is awake and online.
"""
import argparse

RELAY = 'http://127.0.0.1:__ISOTTY_GATEWAY_PORT__/browser'
ENDPOINT = 'ws://127.0.0.1:__ISOTTY_GATEWAY_PORT__/browser/devtools'
NAME = 'isotty-browser'
HOST = 'the relay at ' + RELAY
KEEP = 'Retry once the host is back, and tell the human.'

# __ISOTTY_CLIENT__


def cmd_status(_args):
    status = ask('GET', RELAY + '/status', timeout=30)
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
    run_main(main)
