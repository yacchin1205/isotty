#!/usr/bin/python3
"""Create and use children of this VM through the IsoTTY gateway.

The gateway runs in the host's isotty daemon. A child is one of two kinds,
and the two share their names:

A child VM is made next to this one with the human's gcloud login. It is
reachable over SSH from this VM only, with a key that exists only here:
create, ssh, stop, start.

A DOK task runs one command in a container on a GPU of Sakura's Koukaryoku
DOK, with the human's API key. It cannot be entered: run it, then read its
output with logs and bring what it left in $SAKURA_ARTIFACT_DIR here with
fetch.

What the project may have of each kind is pinned in .isotty/children.yaml.

status, list and delete are for both. Every child goes when this VM stops
or goes down: a VM is deleted, a task that waits or runs is cancelled.
"""
import argparse
import base64
import getpass
import io
import json
import os
import re
import subprocess
import sys
import tarfile
import tempfile

GATEWAY = 'http://127.0.0.1:__ISOTTY_GATEWAY_PORT__/child'
DOK = 'http://127.0.0.1:__ISOTTY_GATEWAY_PORT__/dok'
KEY_DIR = os.path.expanduser('~/.ssh/isotty-child')
NAME = 'isotty-child'
HOST = 'the gateway of child VMs and DOK tasks at ' + GATEWAY.rsplit('/', 1)[0]
KEEP = 'Keep your work under /workspace, retry once the host is back, and tell the human.'

# __ISOTTY_CLIENT__


def call(method, path, body=None):
    # Making a VM takes minutes.
    return ask(method, GATEWAY + path, body=body, timeout=600)


def dok(method, path, **how):
    # Deleting a task waits for DOK to have stopped it.
    return ask(method, DOK + path, timeout=300, **how)


def served(kind):
    """What the project may have of that kind, None when the host serves
    none of it for this project."""
    try:
        return ask('GET', kind + '/status')
    except Refused as e:
        if e.code == 404:
            return None
        raise


def kind_of(name):
    """'vm' or 'task' for a child of that name, None when there is none."""
    if served(DOK) and any(task['name'] == name for task in dok('GET', '/list')['tasks']):
        return 'task'
    if served(GATEWAY) and any(child['Name'] == name for child in call('GET', '/list')['children']):
        return 'vm'
    return None


def only(kind, name, instead):
    """Ends the command with why it is not for the child of that name."""
    found = kind_of(name)
    if found is None:
        raise SystemExit(f'{NAME}: no child named {name}; `{NAME} list` shows the children')
    if found != kind:
        what = 'a DOK task, which cannot be entered, stopped or started' if found == 'task' else 'a child VM'
        raise SystemExit(f'{NAME}: {name} is {what}; {instead}')


def key_path(name):
    return os.path.join(KEY_DIR, name)


def info_path(name):
    return os.path.join(KEY_DIR, name + '.json')


def known_hosts():
    return os.path.join(KEY_DIR, 'known_hosts')


def load_info(name):
    try:
        with open(info_path(name), encoding='utf-8') as f:
            return json.load(f)
    except FileNotFoundError:
        raise SystemExit(f'isotty-child: no key for {name} here; `isotty-child list` shows the children, `create` makes one')


def print_tasks(tasks):
    for task in tasks:
        code = '-' if task['exit_code'] is None else task['exit_code']
        seconds = '-' if task['execution_seconds'] is None else f"{task['execution_seconds']}s"
        print(f"{task['name']}\t{task['status']}\t{task['plan']}\t{task['image']}\texit {code}\t{seconds}\t{'artifact' if task['artifact'] else '-'}")


def print_children(children):
    for child in children:
        ports = ','.join(str(p) for p in child.get('Expose') or []) or '-'
        print(f"{child['Name']}\t{child['Status']}\t{child['MachineType']}\t{child['InternalIP']}\t{child['ExternalIP'] or '-'}\t{ports}")


def cmd_status(args):
    vms, tasks = served(GATEWAY), served(DOK)
    if vms is None and tasks is None:
        raise SystemExit(f'{NAME}: the host serves neither child VMs nor DOK tasks for this project; the human adds what it may have with `isotty host children add`')
    if vms is not None:
        agreement = vms['agreement']
        print(f"Child VMs are created through the isotty gateway next to {vms['parent']}. This project may have:")
        print(f"  up to {agreement['max']} child VM(s) of type {', '.join(agreement['machine_types'])}")
        print(f"  boot disk up to {agreement['max_boot_disk_size']} (default {vms['defaults']['BootDiskSize']})")
        print(f"  ports open to the world: {', '.join(str(p) for p in agreement['expose']) or 'none'}")
        print(f"  default image: {vms['defaults']['ImageProject']}/{vms['defaults']['ImageFamily']}")
    if tasks is not None:
        agreement = tasks['agreement']
        print("DOK tasks run on a GPU of Sakura's Koukaryoku DOK through the isotty gateway. This project may have:")
        print(f"  up to {agreement['max']} task(s) waiting or running, on the plan(s) {', '.join(agreement['plans'])}")
        print(f"  a time limit of up to {agreement['max_time_limit']} for a task, 10m at least")
        print(f"  input of up to {tasks['max_input'] >> 20} MiB for a task; what is larger, the container fetches itself")


def cmd_list(args):
    if served(GATEWAY) is not None:
        print_children(call('GET', '/list')['children'])
    if served(DOK) is not None:
        print_tasks(dok('GET', '/list')['tasks'])


def cmd_create(args):
    body = {
        'name': args.name, 'user': getpass.getuser(), 'machine_type': args.machine_type,
        'boot_disk_size': args.boot_disk_size or '', 'image_family': args.image_family or '',
        'image_project': args.image_project or '', 'expose': args.expose,
    }
    answer = call('POST', '/create', body)
    child = answer['child']
    os.makedirs(KEY_DIR, mode=0o700, exist_ok=True)
    with open(key_path(args.name), 'w', encoding='utf-8', opener=lambda p, f: os.open(p, f, 0o600)) as f:
        f.write(answer['private_key'])
    with open(info_path(args.name), 'w', encoding='utf-8') as f:
        json.dump({'user': answer['user'], 'internal_ip': child['InternalIP'], 'external_ip': child['ExternalIP'], 'instance': child['Instance']}, f)
    print(f"# {child['Instance']} {child['Status']}; ssh with `isotty-child ssh {args.name}`", file=sys.stderr)
    print_children([child])


def seconds(text):
    """30m, 2h or 1200s as seconds."""
    m = re.fullmatch(r'([1-9][0-9]*)([smh])', text)
    if m is None:
        raise SystemExit(f'{NAME}: write the time limit as 30m, 2h or 1200s, not {text}')
    return int(m[1]) * {'s': 1, 'm': 60, 'h': 3600}[m[2]]


def cmd_run(args):
    if not args.command:
        raise SystemExit(f'{NAME}: give the command to run after --')
    body = {'name': args.name, 'plan': args.plan, 'image': args.image, 'command': args.command,
            'time_limit': seconds(args.time_limit) if args.time_limit else 0}
    if args.input:
        packed = io.BytesIO()
        with tarfile.open(fileobj=packed, mode='w:gz') as tar:
            for entry in sorted(os.listdir(args.input)):
                tar.add(os.path.join(args.input, entry), arcname=entry)
        limit = dok('GET', '/status')['max_input']
        if packed.tell() > limit:
            raise SystemExit(f'{NAME}: {args.input} is {packed.tell()} bytes packed, over the {limit} a task is handed; have the container fetch what is larger')
        body['input'] = base64.b64encode(packed.getvalue()).decode()
    task = dok('POST', '/run', body=body)['task']
    print(f"# DOK task {task['task']} {task['status']}; `{NAME} list` tells how it stands, `logs {args.name}` and `fetch {args.name} <dir>` read what it left", file=sys.stderr)
    print_tasks([task])


def cmd_logs(args):
    try:
        with connect('GET', DOK + '/logs', params={'name': args.name}, timeout=300) as response:
            while chunk := response.read(1 << 16):
                sys.stdout.buffer.write(chunk)
    except Refused as e:
        if e.code == 404:
            only('task', args.name, f'`{NAME} ssh {args.name}` reads what is on it')
        raise


def cmd_fetch(args):
    try:
        with connect('GET', DOK + '/fetch', params={'name': args.name}, timeout=300) as response, tempfile.TemporaryFile() as packed:
            while chunk := response.read(1 << 20):
                packed.write(chunk)
            packed.seek(0)
            os.makedirs(args.dir, exist_ok=True)
            with tarfile.open(fileobj=packed, mode='r:gz') as tar:
                names = [name for name in tar.getnames() if name != '.']
                tar.extractall(args.dir, filter='data')
    except Refused as e:
        if e.code == 404:
            only('task', args.name, f'`{NAME} ssh {args.name}` reads what is on it')
        raise
    print(f"# {len(names)} file(s) of {args.name} in {args.dir}", file=sys.stderr)
    for name in names:
        print(name)


def cmd_ssh(args):
    if not os.path.exists(info_path(args.name)):
        only('vm', args.name, f'`{NAME} logs {args.name}` and `{NAME} fetch {args.name} <dir>` read what it left')
    info = load_info(args.name)
    # The host key is filed under the instance name: an internal IP is
    # reused by the next child, whose key differs.
    command = [
        'ssh', '-i', key_path(args.name),
        '-o', 'IdentitiesOnly=yes',
        '-o', 'StrictHostKeyChecking=accept-new',
        '-o', 'UserKnownHostsFile=' + known_hosts(),
        '-o', 'HostKeyAlias=' + info['instance'],
        f"{info['user']}@{info['internal_ip']}",
    ] + args.command
    os.execvp('ssh', command)


def cmd_power(args):
    try:
        answer = call('POST', '/' + args.command_name, {'name': args.name})
    except Refused as e:
        if e.code == 404:
            only('vm', args.name, f'`{NAME} delete {args.name}` cancels it')
        raise
    child = answer['child']
    if os.path.exists(info_path(args.name)):
        info = load_info(args.name)
        info.update({'internal_ip': child['InternalIP'], 'external_ip': child['ExternalIP']})
        with open(info_path(args.name), 'w', encoding='utf-8') as f:
            json.dump(info, f)
    print(f"# {child['Instance']} {child['Status']}", file=sys.stderr)
    print_children([child])


def cmd_delete(args):
    kind = kind_of(args.name)
    if kind is None:
        raise SystemExit(f'{NAME}: no child named {args.name}; `{NAME} list` shows the children')
    if kind == 'task':
        answer = dok('POST', '/delete', body={'name': args.name})
        print(f"# deleted DOK task {answer['task']}", file=sys.stderr)
        return
    answer = call('POST', '/delete', {'name': args.name})
    for path in (key_path(args.name), info_path(args.name)):
        try:
            os.remove(path)
        except FileNotFoundError:
            pass
    if os.path.exists(known_hosts()):
        subprocess.run(['ssh-keygen', '-q', '-R', answer['instance'], '-f', known_hosts()], check=False, capture_output=True)
    print(f"# deleted {answer['instance']}", file=sys.stderr)


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    sub = parser.add_subparsers(dest='command_name', required=True)
    p = sub.add_parser('status', help='check that the gateway is reachable and show what this project may create and run')
    p.set_defaults(func=cmd_status)
    p = sub.add_parser('list', help='show the child VMs (name, status, machine type, internal IP, external IP, open ports) and the DOK tasks (name, status, plan, image, exit code, seconds run, artifact)')
    p.set_defaults(func=cmd_list)
    p = sub.add_parser('run', help='run a command as a DOK task: isotty-child run <name> --plan <plan> --image <image> -- <command>')
    p.add_argument('name', help='short name, for example eval')
    p.add_argument('--plan', required=True, help='one of the plans `status` lists')
    p.add_argument('--image', required=True, help='container image with sh in it, and CUDA for a GPU; with curl, wget or python3 when --input is given')
    p.add_argument('--time-limit', help='for example 30m; the longest `status` shows when omitted, 10m at least')
    p.add_argument('--input', metavar='DIR', help='directory whose contents the command finds in the directory it starts in')
    p.set_defaults(func=cmd_run)
    p = sub.add_parser('logs', help='print what a DOK task that ran wrote to its standard output and error')
    p.add_argument('name')
    p.set_defaults(func=cmd_logs)
    p = sub.add_parser('fetch', help='unpack into <dir> what a DOK task that ended left in $SAKURA_ARTIFACT_DIR')
    p.add_argument('name')
    p.add_argument('dir')
    p.set_defaults(func=cmd_fetch)
    p = sub.add_parser('create', help='create a child VM and keep its SSH key here')
    p.add_argument('name', help='short name, for example web')
    p.add_argument('--machine-type', required=True, help='one of the types `status` lists')
    p.add_argument('--boot-disk-size', help='for example 100GB; the default is what `status` shows')
    p.add_argument('--image-family')
    p.add_argument('--image-project')
    p.add_argument('--expose', type=int, action='append', default=[], help='port to open to the world (repeatable); only the ports `status` lists')
    p.set_defaults(func=cmd_create)
    p = sub.add_parser('ssh', help='open a shell on a child, or run a command there: isotty-child ssh <name> -- <command>')
    p.add_argument('name')
    p.add_argument('command', nargs=argparse.REMAINDER)
    p.set_defaults(func=cmd_ssh)
    p = sub.add_parser('stop', help='stop a child VM; it keeps its disk and key, and start brings it back')
    p.add_argument('name')
    p.set_defaults(func=cmd_power)
    p = sub.add_parser('start', help='start a stopped child VM; it gets a new external IP, so set its DNS records again')
    p.add_argument('name')
    p.set_defaults(func=cmd_power)
    p = sub.add_parser('delete', help='delete a child VM and its key, or cancel a DOK task and remove its record and input')
    p.add_argument('name')
    p.set_defaults(func=cmd_delete)
    # The command of a task has options of its own, which argparse would
    # take for this command's wherever they stand: it is cut off first.
    argv, command = sys.argv[1:], []
    if argv[:1] == ['run'] and '--' in argv:
        argv, command = argv[:argv.index('--')], argv[argv.index('--') + 1:]
    args = parser.parse_args(argv)
    if args.command_name == 'run':
        args.command = command
    elif getattr(args, 'command', None) and args.command[0] == '--':
        args.command = args.command[1:]
    args.func(args)


if __name__ == '__main__':
    run_main(main)
