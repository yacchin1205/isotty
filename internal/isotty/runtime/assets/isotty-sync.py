#!/usr/bin/python3
"""Tell how this VM stands: whether its setup is done, and the sync of
/workspace from the host.

`isotty up` lets the human in once an agent can be started, and goes on
setting the VM up in the background: the commands and skills of what the
project uses, its packages, the sync. The host writes how that stands to
__ISOTTY_SETUP_STATE__, and how the sync stands to __ISOTTY_SYNC_STATE__ every
__ISOTTY_SYNC_INTERVAL__ seconds while its isotty daemon holds this VM, until
the first sync is done. While the host is asleep or offline, or its daemon
is not running, nobody writes the sync state, and one older than
__ISOTTY_SYNC_STALE__ seconds says only how it stood then.

The sync leaves some of the project on the host: what usually holds
secrets, .env and keys, and what is large and made again here,
node_modules. The state of a sync that is done lists what the project
holds of those, so that none is taken for a file the project lacks.
"""
import argparse
import json
import os
import sys
import time

STATE = '__ISOTTY_SYNC_STATE__'
SETUP = '__ISOTTY_SETUP_STATE__'
STALE = int('__ISOTTY_SYNC_STALE__')
# Which sync each conversation was told the kept paths of.
TOLD = os.path.expanduser('~/.cache/isotty-sync')


def read(path=STATE):
    """The state and its age in seconds, or (None, None) before the first one."""
    try:
        with open(path, encoding='utf-8') as f:
            state = json.load(f)
    except FileNotFoundError:
        return None, None
    return state, time.time() - os.stat(path).st_mtime


def describe(state, age):
    if state is None:
        return 'no sync state has been written yet'
    if state['done']:
        return 'done'
    line = 'syncing: ' + state['status']
    if state.get('expected_files'):
        line += f" ({state['received_files']}/{state['expected_files']} files staged)"
    if age > STALE:
        line += (f'; not updated for {int(age)} seconds, since the host is not reachable '
                 '(asleep, offline, or its isotty daemon not running); waiting for it to come back')
    return line


def describe_kept(state):
    """What the project holds that is not in /workspace, or '' for nothing."""
    kept = (state or {}).get('kept') or []
    if not kept:
        return ''
    return ('The project on the host also holds these, which the sync keeps there and /workspace lacks: '
            + ', '.join(kept) + '. Do not take one for absent, and do not make one in its place: if the work '
            'needs it, tell the human, who lets it through with `isotty host sync add <path>` on the host '
            'and `isotty up`.')


def setup_failed(setup):
    return (f"setting this VM up failed at \"{setup['failed_step']}\": {setup['error']}. What came after it "
            'was not done. Tell the human to leave the session and run `isotty up` again on the host')


def describe_setup(setup):
    """A VM set up by an isotty that told nothing of it is set up."""
    if setup is None or setup['state'] == 'done':
        return 'done'
    if setup['state'] == 'failed':
        return setup_failed(setup)
    line = 'still going on; not there yet: ' + ', '.join(setup.get('pending') or [])
    if setup.get('now'):
        line += f" (now: {setup['now']})"
    return line


def cmd_status(_args):
    print('setup: ' + describe_setup(read(SETUP)[0]))
    state, age = read()
    print('sync: ' + describe(state, age))
    if state is not None and state['done'] and describe_kept(state):
        print(describe_kept(state))


def cmd_wait(args):
    last = None
    while True:
        setup, _ = read(SETUP)
        if setup is not None and setup['state'] == 'failed':
            raise SystemExit('isotty-sync: ' + setup_failed(setup))
        pending = (setup or {}).get('pending') or [] if setup and setup['state'] == 'running' else []
        if args.what:
            if args.what not in pending:
                print(f'{args.what}: there')
                return
            line = 'setup: ' + describe_setup(setup)
        elif pending:
            line = 'setup: ' + describe_setup(setup)
        else:
            state, age = read()
            line = 'sync: ' + describe(state, age)
            if state is not None and state['done']:
                print(line, flush=True)
                if describe_kept(state):
                    print(describe_kept(state), flush=True)
                return
        if line != last:
            print(line, flush=True)
            last = line
        time.sleep(5)


def tell_once(session):
    """Whether this conversation has yet to be told of the sync that is
    done now; it is told once, since the list does not change until the
    next `isotty up` writes the state again."""
    stamp = str(os.stat(STATE).st_mtime_ns)
    path = os.path.join(TOLD, session)
    try:
        with open(path, encoding='utf-8') as f:
            if f.read() == stamp:
                return False
    except FileNotFoundError:
        pass
    os.makedirs(TOLD, exist_ok=True)
    with open(path, 'w', encoding='utf-8') as f:
        f.write(stamp)
    return True


def cmd_hook(_args):
    """UserPromptSubmit hook of Claude Code and Codex: once the setup and
    the first sync are done, it tells a conversation once what the sync
    keeps on the host, and nothing after."""
    session = json.load(sys.stdin)['session_id']
    notes = []
    setup, _ = read(SETUP)
    if setup is not None and setup['state'] == 'failed':
        notes.append(f"isotty: setting this VM up failed at \"{setup['failed_step']}\", and what came after it was not "
                     'done; `isotty-sync status` shows the error. Tell the human to leave the session and run '
                     '`isotty up` again on the host.')
    elif setup is not None and setup['state'] == 'running':
        notes.append(f'isotty: this VM is still being set up in the background ({describe_setup(setup)}). '
                     'A command, a skill or a package of those may be missing until then, not for good: '
                     'run `isotty-sync wait <name>` for one of them, or `isotty-sync wait` for all of it.')
    state, age = read()
    if state is not None and not state['done']:
        notes.append(f'isotty: /workspace is not fully synced from the host yet ({describe(state, age)}). '
                     'Files may be missing until it is; run `isotty-sync wait` before relying on them.')
    elif state is not None and describe_kept(state) and tell_once(session):
        notes.append('isotty: ' + describe_kept(state) + ' `isotty-sync status` lists them again.')
    if notes:
        json.dump({'hookSpecificOutput': {'hookEventName': 'UserPromptSubmit', 'additionalContext': ' '.join(notes)}}, sys.stdout)


def main():
    parser = argparse.ArgumentParser(prog='isotty-sync', description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    sub = parser.add_subparsers(dest='command', required=True)
    sub.add_parser('status', help='how the setup and the sync stand').set_defaults(func=cmd_status)
    wait = sub.add_parser('wait', help='wait until the setup and the first sync are done, or until one thing of the setup is there')
    wait.add_argument('what', nargs='?', help='a name the status lists as not there yet')
    wait.set_defaults(func=cmd_wait)
    sub.add_parser('hook', help='the agents\' prompt hook').set_defaults(func=cmd_hook)
    args = parser.parse_args()
    args.func(args)


if __name__ == '__main__':
    main()
