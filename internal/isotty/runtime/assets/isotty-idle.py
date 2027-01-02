#!/usr/bin/python3
"""Power the VM off once no agent has had work for a while.

The agents' hooks call `isotty-idle hook <agent>` as a session starts a
turn, ends one, is interrupted or ends, and as it is about to ask the
human in the terminal, for an approval or with a question; each session's state is a file
under __ISOTTY_IDLE_STATE__. `isotty-idle check`, run every minute by a
systemd timer, powers the VM off when no live session has work and none
has had any for the time in __ISOTTY_IDLE_CONFIG__. A session has work
from a prompt until its turn ends, and after that while Claude Code still
has background tasks or scheduled prompts that will wake it.

Some time before the power-off the check tells each session that it is
coming, with a prompt typed into its pane, so that an agent can leave word
of what waits. That turn is not work: the VM powers off when it was going
to, whatever the turn does.
"""
import argparse
import base64
import json
import os
import pwd
import re
import shlex
import subprocess
import sys
import time

STATE_DIR = '__ISOTTY_IDLE_STATE__'
CONFIG = '__ISOTTY_IDLE_CONFIG__'
LAST_WORK = '__ISOTTY_IDLE_LAST_WORK__'
EVENTS = '__ISOTTY_EVENTS__'
OPECO_SESSION = '__ISOTTY_OPECO_SESSION__'
OPECO_DIR = '__ISOTTY_OPECO_DIR__'
KERNEL_STAT = '__ISOTTY_KERNEL_STAT__'
NOTICE = '__ISOTTY_IDLE_NOTICE__'
UNREAD = '__ISOTTY_IDLE_UNREAD__'
NOTES = '__ISOTTY_NOTES__'
PADS = '__ISOTTY_IDLE_PADS__'
WAKE = '__ISOTTY_WAKE__'

WORKING, WAITING, IDLE = 'working', 'waiting', 'idle'
# A session the check told of the power-off is NOTICED until that prompt
# reaches it, and has its FAREWELL turn from then until the turn ends.
NOTICED, FAREWELL = 'noticed', 'farewell'
SHELLS = {'sh', 'bash', 'dash', 'zsh'}


def proc_stat(pid):
    """The command name, parent and start time of a process, or None."""
    try:
        with open(f'/proc/{pid}/stat', encoding='utf-8') as f:
            stat = f.read()
    except FileNotFoundError:
        return None
    # The name is in parentheses and may hold spaces; the fields follow it.
    name = stat[stat.index('(') + 1:stat.rindex(')')]
    fields = stat[stat.rindex(')') + 2:].split()
    return name, int(fields[1]), fields[19]


def agent_process():
    """The agent that runs the hook: the first ancestor that is not a
    shell, since an agent may run its hooks through one."""
    pid = os.getppid()
    while True:
        stat = proc_stat(pid)
        if stat is None:
            raise SystemExit(f'isotty-idle: the process {pid} that ran the hook is gone')
        name, parent, start = stat
        if name not in SHELLS:
            return pid, start
        pid = parent


def state_path(agent, session):
    return os.path.join(STATE_DIR, f'{agent}-{session}.json')


def read_state(path):
    with open(path, encoding='utf-8') as f:
        return json.load(f)


def write_state(path, state):
    next_path = path + '.next'
    with open(next_path, 'w', encoding='utf-8') as f:
        json.dump(state, f)
    os.replace(next_path, path)


def cmd_hook(args):
    event = json.load(sys.stdin)
    name = event['hook_event_name']
    path = state_path(args.agent, event['session_id'])
    if name == 'SessionEnd':
        if os.path.exists(path):
            os.remove(path)
        return
    if name == 'PermissionRequest':
        # The approval stays the human's: nothing is decided here, and the
        # dialog comes up as it would.
        if unseen():
            tool = json.dumps(event['tool_input'], ensure_ascii=False)
            subprocess.run([OPECO_SESSION, 'notify', f"isotty: the agent waits in the terminal for your approval of {event['tool_name']}: {tool[:300]}"], check=True)
        print('{}')
        return
    if name == 'PreToolUse':
        # The agent's question in a dialog of the terminal.
        if unseen():
            print(json.dumps({'hookSpecificOutput': {'hookEventName': 'PreToolUse', 'permissionDecision': 'deny',
                                                     'permissionDecisionReason': UNSEEN_QUESTION}}))
        else:
            print('{}')
        return
    before = read_state(path) if os.path.exists(path) else None
    current = before['state'] if before else None
    at = time.time()
    if name == 'UserPromptSubmit':
        # The first prompt after the notice is the notice. Its turn is not
        # work, so the time the session last had work stays.
        state = FAREWELL if current == NOTICED else WORKING
    elif name == 'Stop':
        if current != FAREWELL and not event['stop_hook_active'] and unseen():
            # The turn goes on once, with this as its prompt: the session
            # stays as it was, working.
            print(json.dumps({'decision': 'block', 'reason': UNSEEN}))
            return
        # Claude Code tells what will wake the session again; Codex has
        # nothing that does.
        pending = event.get('background_tasks') or event.get('session_crons')
        state = WAITING if pending and current != FAREWELL else IDLE
        # Codex reads a Stop hook's stdout as JSON.
        print('{}')
    elif name in ('Notification', 'Interrupt'):
        # A turn the human interrupted ends without Stop: Claude Code's
        # idle prompt, or Codex's Interrupt, says the session waits for input.
        if current not in (WORKING, FAREWELL):
            return
        state = IDLE
    else:
        raise SystemExit(f'isotty-idle: unexpected hook event {name}')
    if FAREWELL in (current, state):
        at = before['at']
    pid, start = agent_process()
    write_state(path, {'agent': args.agent, 'session': event['session_id'], 'state': state,
                       'pid': pid, 'pid_start': start, 'at': at})


UNSEEN = ('isotty: no terminal is attached to this session, so the human does not see what you wrote here. '
          'If it needs them, a question to answer or a result they wait for, tell them through opeco now, '
          'a notification or a request; if they have it already, or nothing of it needs them, end the turn.')


UNSEEN_QUESTION = ('isotty: no terminal is attached to this session, so the human does not see a question asked here, '
                   'and the turn would wait on it. Ask them through opeco, a request with the choices.')


def unseen():
    """True when what the agent writes reaches no human: it runs in tmux
    and no terminal is attached there, while opeco would reach them. An
    agent outside tmux runs in a terminal of its own."""
    if not os.environ.get('TMUX') or not os.path.exists(OPECO_SESSION) or not os.path.isdir(OPECO_DIR):
        return False
    # Every client of the server, not those of one session: a second
    # terminal attaches to a session of its own that shows the same windows.
    clients = subprocess.run(['tmux', 'list-clients'], capture_output=True, text=True, check=True)
    return not clients.stdout.strip()


def alive(state):
    stat = proc_stat(state['pid'])
    return stat is not None and stat[2] == state['pid_start']


def boot_time():
    with open(KERNEL_STAT, encoding='utf-8') as f:
        for line in f:
            if line.startswith('btime '):
                return int(line.split()[1])
    raise SystemExit(f'isotty-idle: {KERNEL_STAT} has no btime')


def record(event):
    event['time'] = time.strftime('%Y-%m-%dT%H:%M:%SZ', time.gmtime())
    os.makedirs(os.path.dirname(EVENTS), exist_ok=True)
    with open(EVENTS, 'a', encoding='utf-8') as f:
        f.write(json.dumps(event, separators=(',', ':')) + '\n')


def cmd_check(_args):
    with open(CONFIG, encoding='utf-8') as f:
        config = json.load(f)
    seconds, notice = config['seconds'], config['notice_seconds']
    now = time.time()
    # The last up counts as work: it writes the configuration.
    last = max(boot_time(), os.stat(CONFIG).st_mtime)
    working = False
    idle = []
    for name in os.listdir(STATE_DIR):
        if not name.endswith('.json'):
            continue
        path = os.path.join(STATE_DIR, name)
        state = read_state(path)
        if not alive(state):
            # The agent exited without SessionEnd, or the VM restarted.
            os.remove(path)
            continue
        if state['state'] in (WORKING, WAITING):
            working = True
        if state['state'] == IDLE:
            idle.append(path)
        last = max(last, state['at'])
    if working:
        write_state(LAST_WORK, {'at': now})
        return
    if tell_unread(idle) or tell_pads(idle) or seconds == 0:
        return
    if os.path.exists(LAST_WORK):
        last = max(last, read_state(LAST_WORK)['at'])
    if now - last < seconds:
        if notice and now - last >= seconds - notice:
            give_notice(idle, last, round((last + seconds - now) / 60))
        return
    reason = f'no agent work for {int(now - last) // 60} minutes'
    record({'type': 'idle-stop', 'result': reason})
    tell_opeco(f'VM powered off: {reason}')
    subprocess.run(['systemctl', 'poweroff'], check=True)


def give_notice(paths, last, minutes):
    """Tells each session without work that the VM powers off in minutes,
    once for the time without work that began at last."""
    if os.path.exists(NOTICE) and read_state(NOTICE)['for'] == last:
        return
    write_state(NOTICE, {'for': last})
    prompt = (f'isotty: this VM powers off in about {minutes} minutes, as no agent has had work. '
              'If your work waits for the human, or the next session needs to know something to go on, '
              'leave word of it now where they will find it; if not, end the turn without doing anything. '
              'Nothing you start now keeps the VM up.')
    told = 0
    for path in paths:
        state = read_state(path)
        owner = pwd.getpwuid(os.stat(path).st_uid).pw_name
        # NOTICED first: the prompt's own hook must find it.
        write_state(path, dict(state, state=NOTICED))
        said = subprocess.run(['sudo', '-u', owner, '-H', WAKE, 'say', state['session'],
                               base64.b64encode(prompt.encode()).decode()], capture_output=True, text=True)
        if said.returncode != 0:
            # No pane to type into: the session is not told, and stays as it was.
            write_state(path, state)
            print(f"isotty-idle: {state['session']} was not told: {said.stderr.strip()}", file=sys.stderr)
            continue
        told += 1
    record({'type': 'idle-notice', 'result': f'told {told} sessions of the power-off in about {minutes} minutes'})


def tell_unread(paths):
    """Tells the session that last had work that the human sent word through
    opeco, once for each word: an agent without work reads no response, and
    nothing else tells it of one. The agent reads it itself, so the word is
    handed over once, to the one that acts on it. True when a session was
    told."""
    if not paths or not os.path.exists(OPECO_SESSION) or not os.path.isdir(OPECO_DIR):
        return False
    owner = pwd.getpwuid(os.stat(OPECO_DIR).st_uid).pw_name
    try:
        pending = subprocess.run(['sudo', '-u', owner, '-H', OPECO_SESSION, 'pending'], capture_output=True, text=True, check=True, timeout=60)
    except (subprocess.SubprocessError, OSError) as e:
        # The power-off must not wait for opeco; what failed is in the journal.
        print(f'isotty-idle: the opeco session was not asked for unread responses: {e}', file=sys.stderr)
        return False
    if not pending.stdout:
        # No session is kept, or opeco could not tell, which the client recorded.
        return False
    said = re.fullmatch(r'(\d+) unread response\(s\) through (\d+) in session (\S+)\n', pending.stdout)
    if said is None:
        print(f'isotty-idle: opeco told of unread responses in words not known here: {pending.stdout!r}', file=sys.stderr)
        return False
    count, unread = said[1], {'session': said[3], 'through': int(said[2])}
    if count == '0' or os.path.exists(UNREAD) and read_state(UNREAD) == unread:
        return False
    path = max(paths, key=lambda path: read_state(path)['at'])
    state = read_state(path)
    prompt = (f'isotty: the human sent word through opeco while no agent had work ({count} unread). '
              'Read it with responses_wait of opeco and act on it, telling them through opeco what you do.')
    told = subprocess.run(['sudo', '-u', pwd.getpwuid(os.stat(path).st_uid).pw_name, '-H', WAKE, 'say', state['session'],
                           base64.b64encode(prompt.encode()).decode()], capture_output=True, text=True)
    if told.returncode != 0:
        print(f"isotty-idle: {state['session']} was not told of the opeco responses: {told.stderr.strip()}", file=sys.stderr)
        return False
    write_state(UNREAD, unread)
    record({'type': 'opeco-unread', 'result': f"told {state['session']} of {count} unread responses"})
    return True


def tell_pads(paths):
    """Tells the session that last had work of the pads others wrote on
    while no agent had work, once for each writing: an agent without work
    reads no pad. True when a session was told."""
    if not paths or not os.path.exists(NOTES):
        return False
    path = max(paths, key=lambda path: read_state(path)['at'])
    state = read_state(path)
    owner = pwd.getpwuid(os.stat(path).st_uid).pw_name
    seen = read_state(PADS) if os.path.exists(PADS) else None
    try:
        asked = subprocess.run(['sudo', '-u', owner, '-H', NOTES, 'news'], input=json.dumps(seen), capture_output=True, text=True, timeout=60)
    except (subprocess.TimeoutExpired, OSError) as e:
        # The power-off must not wait for the host; what failed is in the journal.
        print(f'isotty-idle: the pads were not asked after: {e}', file=sys.stderr)
        return False
    if asked.returncode != 0:
        # The host asleep or offline, among the reasons.
        print(f'isotty-idle: the pads were not asked after: {asked.stderr.strip()}', file=sys.stderr)
        return False
    answer = json.loads(asked.stdout)
    if answer['news']:
        reads = '; '.join(f"isotty-notes changes {shlex.quote(pad['title'])} --since {pad['since']}" for pad in answer['news'])
        prompt = ('isotty: others wrote on the pads of this project while no agent had work. '
                  f'Read what they added and act on what is for you: {reads}')
        told = subprocess.run(['sudo', '-u', owner, '-H', WAKE, 'say', state['session'],
                               base64.b64encode(prompt.encode()).decode()], capture_output=True, text=True)
        if told.returncode != 0:
            print(f"isotty-idle: {state['session']} was not told of the pads: {told.stderr.strip()}", file=sys.stderr)
            return False
        record({'type': 'pads-written', 'result': f"told {state['session']} of {len(answer['news'])} pads others wrote on"})
    write_state(PADS, answer['state'])
    return bool(answer['news'])


def tell_opeco(text):
    """Tells the devices of the opeco session the VM keeps, as its owner,
    when it keeps one: a notification, so the agent's last status stays on
    the card. The client records what it could not send and
    never fails, so the power-off goes on whatever happens here."""
    if not os.path.exists(OPECO_SESSION) or not os.path.isdir(OPECO_DIR):
        return
    owner = pwd.getpwuid(os.stat(OPECO_DIR).st_uid).pw_name
    try:
        subprocess.run(['sudo', '-u', owner, '-H', OPECO_SESSION, 'notify', text], check=True, timeout=60)
    except (subprocess.SubprocessError, OSError) as e:
        # The power-off goes on; what could not be told is in the journal.
        print(f'isotty-idle: the opeco session was not told: {e}', file=sys.stderr)


def main():
    parser = argparse.ArgumentParser(prog='isotty-idle', description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    sub = parser.add_subparsers(dest='command', required=True)
    hook = sub.add_parser('hook', help='the agents\' hook')
    hook.add_argument('agent', choices=['claude', 'codex'])
    hook.set_defaults(func=cmd_hook)
    sub.add_parser('check', help='power the VM off when no agent has had work for the configured time').set_defaults(func=cmd_check)
    args = parser.parse_args()
    args.func(args)


if __name__ == '__main__':
    main()
