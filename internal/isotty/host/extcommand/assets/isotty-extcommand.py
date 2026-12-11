#!/usr/bin/env python3
"""Run a command the human registered on the host, through the IsoTTY
gateway.

Each command is a link to this script named isotty-extcommand-<name>. The
host runs its own command in its copy of this workspace, in the directory
this one is run in, with the arguments given here after the ones the human
registered. Standard input, output and error are carried both ways, and the
exit code is the command's. The host waits for the sync before the run, so
it sees what was written here, and after it, so what it wrote is here when
this returns.
"""
import json
import os
import signal
import socket
import struct
import sys
import threading

GATEWAY = ('127.0.0.1', __ISOTTY_GATEWAY_PORT__)
PREFIX = 'isotty-extcommand-'


def fail(message):
    sys.stderr.write(os.path.basename(sys.argv[0]) + ': ' + message + '\n')
    sys.exit(255)


def read_response(sock):
    """The gateway's answer to the upgrade, and the bytes after it."""
    data = b''
    while b'\r\n\r\n' not in data:
        chunk = sock.recv(4096)
        if not chunk:
            fail('the gateway closed the connection without answering')
        data += chunk
    head, rest = data.split(b'\r\n\r\n', 1)
    return head.decode('latin-1'), rest


class Frames:
    """Frames of the gateway: a kind byte, a big-endian length, the bytes."""

    def __init__(self, sock, rest):
        self.sock = sock
        self.buf = rest

    def _take(self, n):
        while len(self.buf) < n:
            chunk = self.sock.recv(65536)
            if not chunk:
                return None
            self.buf += chunk
        data, self.buf = self.buf[:n], self.buf[n:]
        return data

    def read(self):
        header = self._take(5)
        if header is None:
            return None, None
        kind, length = header[:1], struct.unpack('>I', header[1:])[0]
        data = self._take(length)
        if data is None:
            return None, None
        return kind, data


def send(sock, kind, data=b''):
    sock.sendall(kind + struct.pack('>I', len(data)) + data)


def main():
    # A reader that stops early ends this as it ends any command, not with a traceback.
    signal.signal(signal.SIGPIPE, signal.SIG_DFL)
    me = os.path.basename(sys.argv[0])
    if not me.startswith(PREFIX):
        fail(f'run this as {PREFIX}<name>, one of the links `isotty up` made for the commands the human registered')
    name = me[len(PREFIX):]
    try:
        sock = socket.create_connection(GATEWAY, timeout=30)
    except OSError as e:
        fail(f'the gateway at {GATEWAY[0]}:{GATEWAY[1]} is not reachable ({e}); '
             'the host is asleep or offline, or its isotty daemon is not running; tell the human')
    run = json.dumps({'args': sys.argv[1:], 'dir': os.getcwd()})
    sock.sendall((f'GET /extcommand/{name} HTTP/1.1\r\nHost: {GATEWAY[0]}:{GATEWAY[1]}\r\n'
                  f'Connection: Upgrade\r\nUpgrade: isotty-extcommand\r\nX-Isotty-Run: {run}\r\n\r\n').encode())
    head, rest = read_response(sock)
    status = head.split('\r\n', 1)[0]
    if ' 101 ' not in status + ' ':
        length = 0
        for line in head.split('\r\n')[1:]:
            key, _, value = line.partition(':')
            if key.strip().lower() == 'content-length':
                length = int(value.strip())
        body = rest
        while len(body) < length:
            chunk = sock.recv(4096)
            if not chunk:
                break
            body += chunk
        try:
            message = json.loads(body)['error']
        except (ValueError, KeyError, TypeError):
            message = body.decode('utf-8', 'replace').strip() or status
        fail(message)
    sock.settimeout(None)

    def to_host():
        try:
            while True:
                chunk = os.read(0, 65536)
                if not chunk:
                    break
                send(sock, b'i', chunk)
            send(sock, b'e')
        except OSError:
            # No standard input, or the run is over and the connection gone.
            try:
                send(sock, b'e')
            except OSError:
                pass

    threading.Thread(target=to_host, daemon=True).start()
    frames = Frames(sock, rest)
    out, err = sys.stdout.buffer, sys.stderr.buffer
    while True:
        kind, data = frames.read()
        if kind is None:
            fail('the gateway closed the connection before the command ended')
        if kind == b'o':
            out.write(data)
            out.flush()
        elif kind == b'r':
            err.write(data)
            err.flush()
        elif kind == b'x':
            sys.exit(int(data))
        elif kind == b'f':
            fail(data.decode('utf-8', 'replace'))
        else:
            fail(f'unexpected frame {kind!r} from the gateway')


if __name__ == '__main__':
    main()
