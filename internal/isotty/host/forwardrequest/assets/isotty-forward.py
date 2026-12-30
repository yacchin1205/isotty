#!/usr/bin/python3
"""See the ports of this VM forwarded to the human's host, and ask for one
more.

`isotty-forward list` names the forwards: a service listening on the VM's
port is open on the host's loopback at the local port. `isotty-forward
request <port>` asks the human to forward one: the request waits for them
in `isotty review` on the host, up to ten minutes, and on approval prints
the URL the human opens on the host.
"""
import argparse
import sys

GATEWAY = 'http://127.0.0.1:__ISOTTY_GATEWAY_PORT__/forward'
NAME = 'isotty-forward'
HOST = 'the gateway at ' + GATEWAY
KEEP = 'Tell the human.'
# Longer than the gateway holds a request for the human.
WAIT = 11 * 60
# The exit status for a request the human has not decided yet.
UNDECIDED = 2

# __ISOTTY_CLIENT__


def call(method, path, body=None, timeout=30):
    return ask(method, GATEWAY + path, body=body, timeout=timeout)


def show(f):
    print(f"{f['name']}: VM port {f['remote_port']} -> http://localhost:{f['local_port']}/ on the host")


def main():
    parser = argparse.ArgumentParser(prog='isotty-forward', description=__doc__.splitlines()[0])
    sub = parser.add_subparsers(dest='command', required=True)
    sub.add_parser('list', help="the VM's ports forwarded to the host")
    request = sub.add_parser('request', help='ask the human to forward a port of this VM to the host')
    request.add_argument('port', type=int, help='the port a service listens on in this VM')
    request.add_argument('--name', default='', help='a name for the forward, as lowercase letters, digits and -')
    request.add_argument('--reason', default='', help='what the human will open, shown to them as they decide')
    args = parser.parse_args()

    if args.command == 'list':
        forwards = call('GET', '/')
        if not forwards:
            print('no forwards')
        for f in forwards:
            show(f)
        return
    print('waiting for the human to approve the forward in `isotty review` on the host...', file=sys.stderr)
    try:
        forward = call('POST', '/requests', {'remote_port': args.port, 'name': args.name, 'reason': args.reason}, timeout=WAIT)
    except Refused as e:
        if e.code != 409:
            raise
        print(f'{NAME}: {e.message}', file=sys.stderr)
        sys.exit(UNDECIDED)
    show(forward)
    print('the host holds it once its daemon has read the project again, in a few seconds', file=sys.stderr)


if __name__ == '__main__':
    run_main(main)
