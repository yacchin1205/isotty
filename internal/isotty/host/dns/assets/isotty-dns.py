#!/usr/bin/python3
"""Change DNS records through the IsoTTY gateway.

The gateway runs in the host's isotty daemon and calls the project's DNS
provider, Cloud DNS or Route 53, with the human's own login there, under
the names pinned in .isotty/dns.yaml. No credential enters this VM.
"""
import argparse
import sys

GATEWAY = 'http://127.0.0.1:__ISOTTY_GATEWAY_PORT__/dns'
NAME = 'isotty-dns'
HOST = 'the DNS gateway at ' + GATEWAY
KEEP = 'Keep your work under /workspace, retry once the host is back, and tell the human.'

# __ISOTTY_CLIENT__


def provider_refusal(code, payload):
    """Cloud DNS's refusal, which the gateway relays as it is."""
    error = payload.get('error')
    if isinstance(error, dict):
        return f"Cloud DNS answered {error['status']}: {error['message']}"


def call(method, path, body=None, params=None):
    return ask(method, GATEWAY + path, params=params, body=body, timeout=120, describe=provider_refusal)


def print_records(records):
    for record in records:
        line = f"{record['name']}\t{record['type']}\t{record['ttl']}\t{' '.join(record['rrdatas'])}"
        if record.get('unmanaged'):
            # Shown, and not this command's to change.
            line += f"\t({record['unmanaged']}; not changed by isotty-dns)"
        print(line)


def cmd_status(args):
    status = call('GET', '/status')
    print(f"DNS records change through the isotty gateway ({status['provider']}). This project may change:")
    for zone in status['zones']:
        where = zone.get('hosted_zone') or f"{zone['project']}/{zone['managed_zone']}"
        print(f"  {where}: {', '.join(zone['names'])} and the names under them")


def cmd_list(args):
    params = {'name': args.name} if args.name else None
    print_records(call('GET', '/list', params=params)['records'])


def cmd_set(args):
    body = {'name': args.name, 'type': args.type, 'rrdatas': args.rrdata, 'ttl': args.ttl}
    answer = call('POST', '/set', body)
    print(f"# {answer['status']}", file=sys.stderr)
    print_records([answer['record']])


def cmd_delete(args):
    answer = call('POST', '/delete', {'name': args.name, 'type': args.type})
    print(f"# {answer['status']}, was:", file=sys.stderr)
    print_records([answer['record']])


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    sub = parser.add_subparsers(dest='command_name', required=True)
    p = sub.add_parser('status', help='check that the gateway is reachable and show what this project may change')
    p.set_defaults(func=cmd_status)
    p = sub.add_parser('list', help='show the records under the pinned names, or under one name')
    p.add_argument('name', nargs='?')
    p.set_defaults(func=cmd_list)
    p = sub.add_parser('set', help='create a record, or replace the one with the same name and type')
    p.add_argument('type', help='record type, for example A or TXT')
    p.add_argument('name', help='record name, for example app.lab.example.org')
    p.add_argument('rrdata', nargs='+', help='record data, one argument per value')
    p.add_argument('--ttl', type=int, default=300)
    p.set_defaults(func=cmd_set)
    p = sub.add_parser('delete', help='delete the record with this name and type')
    p.add_argument('type')
    p.add_argument('name')
    p.set_defaults(func=cmd_delete)
    args = parser.parse_args()
    args.func(args)


if __name__ == '__main__':
    run_main(main)
