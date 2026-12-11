#!/usr/bin/python3
"""Install what this VM needs and keep it across `isotty up`.

`isotty-runtime <installer> add <entry>...` installs now and records the
entry in the project's .isotty/<installer>.txt, from which every
`isotty up` installs again, after `isotty down` too. The human edits the
same lists with `isotty runtime` on the host. npm and pip are enabled first,
with the Node.js and Python versions they run on.
"""
import argparse
import os
import pathlib
import subprocess
import sys

WORKSPACE = pathlib.Path(__WORKSPACE__)
NODE_SCRIPT = __NODE_SCRIPT__
PYTHON_SCRIPT = __PYTHON_SCRIPT__
PYTHON_ENV = __PYTHON_ENV__
CONTAINERS = __CONTAINERS__


def fail(message):
    sys.stderr.write('isotty-runtime: ' + message + '\n')
    sys.exit(1)


def config(name):
    return WORKSPACE / '.isotty' / name


def load(name):
    path = config(name + '.txt')
    if not path.exists():
        return []
    entries = []
    for line in path.read_text().splitlines():
        line = line.strip()
        if line and not line.startswith('#') and line not in entries:
            entries.append(line)
    return entries


def save(name, entries):
    path = config(name + '.txt')
    if entries:
        path.parent.mkdir(exist_ok=True)
        path.write_text(''.join(e + '\n' for e in entries))
    elif path.exists():
        path.unlink()


def write_version(name, value):
    config('').mkdir(exist_ok=True)
    config(name + '.txt').write_text(value + '\n')


def version(name):
    path = config(name + '.txt')
    return path.read_text().strip() if path.exists() else ''


def check(entry):
    # As the host refuses: the entry goes to the installer as one argument.
    if not entry or entry.startswith('-') or any(c <= ' ' or c == '\x7f' for c in entry):
        fail(f'{entry!r} is not an entry: one that starts with - or holds a space is refused')


def run(argv, env=None):
    result = subprocess.run(argv, env=env)
    if result.returncode != 0:
        fail(f'{" ".join(argv[:3])} ... failed with {result.returncode}; nothing was recorded')


def script(text, **variables):
    run(['bash', '-c', text], env={**os.environ, **variables})


def install(name, entries):
    if name == 'apt':
        run(['sudo', 'apt-get', 'update'])
        run(['sudo', 'env', 'DEBIAN_FRONTEND=noninteractive', 'apt-get', 'install', '-y', '--no-upgrade', *entries])
    elif name == 'npm':
        if not version('node'):
            fail('npm is not enabled; run `isotty-runtime npm enable --node <major>` first')
        run(['npm', 'install', '-g', *entries])
    elif name == 'pip':
        if not version('python'):
            fail('pip is not enabled; run `isotty-runtime pip enable --python <version>` first')
        run(['uv', 'pip', 'install', '--python', PYTHON_ENV + '/bin/python', *entries])
    elif name == 'container':
        for entry in entries:
            if entry not in CONTAINERS:
                fail(f'{entry} is not a container engine isotty installs; {", ".join(CONTAINERS)} is')
            script(CONTAINERS[entry])


def show():
    node, python = version('node'), version('python')
    print('apt:', ' '.join(load('apt')) or '-')
    print('npm:', ' '.join([f'Node.js {node};', *load('npm')]) if node else 'not enabled')
    print('pip:', ' '.join([f'Python {python};', *load('pip')]) if python else 'not enabled')
    print('container:', ' '.join(load('container')) or '-')


def main():
    parser = argparse.ArgumentParser(prog='isotty-runtime', description=__doc__.splitlines()[0])
    sub = parser.add_subparsers(dest='installer', required=True)
    sub.add_parser('show', help='what the project installs')
    for name in ('apt', 'npm', 'pip', 'container'):
        p = sub.add_parser(name)
        actions = p.add_subparsers(dest='action', required=True)
        if name == 'npm':
            enable = actions.add_parser('enable', help='install Node.js of a major version, and npm')
            enable.add_argument('--node', required=True)
        if name == 'pip':
            enable = actions.add_parser('enable', help='make the Python environment of a version, which python3 and pip run')
            enable.add_argument('--python', required=True)
        actions.add_parser('add', help='install now, and at every isotty up').add_argument('entries', nargs='+')
        actions.add_parser('remove', help='no longer install at isotty up; what is installed stays').add_argument('entries', nargs='+')
    args = parser.parse_args()

    if args.installer == 'show':
        show()
        return
    name = args.installer
    if args.action == 'enable':
        if name == 'npm':
            if not args.node.isdigit():
                fail(f'--node takes a major version such as 22, not {args.node!r}')
            script(NODE_SCRIPT, NODE_MAJOR=args.node)
            write_version('node', args.node)
            print(f'Node.js {args.node} is installed, and every isotty up installs it')
        else:
            parts = args.python.split('.')
            if len(parts) != 2 or parts[0] != '3' or not parts[1].isdigit():
                fail(f'--python takes a version such as 3.12, not {args.python!r}')
            script(PYTHON_SCRIPT, PYTHON_VERSION=args.python)
            write_version('python', args.python)
            print(f'python3 and pip run Python {args.python} from {PYTHON_ENV}, and every isotty up makes it again')
        return
    for entry in args.entries:
        check(entry)
    current = load(name)
    if args.action == 'add':
        install(name, args.entries)
        save(name, current + [e for e in args.entries if e not in current])
        print(f'installed, and recorded in .isotty/{name}.txt for every isotty up')
    else:
        missing = [e for e in args.entries if e not in current]
        if missing:
            fail(f'{" ".join(missing)} is not in .isotty/{name}.txt')
        save(name, [e for e in current if e not in args.entries])
        print(f'removed from .isotty/{name}.txt; what is installed stays in this VM until isotty down')


if __name__ == '__main__':
    main()
