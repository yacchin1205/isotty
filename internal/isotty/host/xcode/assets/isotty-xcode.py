#!/usr/bin/env python3
"""Build, test, archive and upload the project's Apple platform apps, and
install them on the human's devices, with the host's Xcode.

The gateway runs in the host's isotty daemon. It builds the host's copy of
this workspace, once the sync has carried it over, with xcodebuild as the
human, within what is pinned in .isotty/xcode.yaml. The log of each run is
kept under /tmp/isotty-xcode/; the build output, archives and signing stay
on the host.
"""
import argparse
import http.client
import json
import os
import re
import sys
import time
import urllib.error
import urllib.parse
import urllib.request

GATEWAY = 'http://127.0.0.1:__ISOTTY_GATEWAY_PORT__/xcode'
OUT_DIR = '/tmp/isotty-xcode'

UNREACHABLE = (
    'isotty-xcode: the Xcode gateway at {gateway} is not reachable ({reason}). '
    'The host is asleep or offline, or its isotty daemon is not running; nothing is queued. '
    'Keep your work under /workspace, retry once the host is back, and tell the human.'
)

# What of a log is printed: xcodebuild's errors and warnings, test results,
# and the last lines. The whole log is in the file printed at the end.
# A diagnostic starts its line (path:line:col: error: ..., xcodebuild:
# error: ...); xcodebuild also lists destinations with an error each,
# indented, which are not.
NOTABLE = re.compile(r'(^\S[^\n]*\b(error|warning): |\*\* .* (SUCCEEDED|FAILED) \*\*|Test Case .* (passed|failed)|Testing failed|Executed \d+ test|^App installed)')
TAIL = 30


def request(method, path, body=None):
    data = None if body is None else json.dumps(body).encode()
    req = urllib.request.Request(GATEWAY + path, data=data, method=method, headers={'Content-Type': 'application/json'})
    try:
        return urllib.request.urlopen(req, timeout=4 * 3600)
    except urllib.error.HTTPError as e:
        raise SystemExit('isotty-xcode: ' + json.load(e)['error'])
    except urllib.error.URLError as e:
        raise SystemExit(UNREACHABLE.format(gateway=GATEWAY, reason=e.reason))


def get(path):
    with request('GET', path) as res:
        return json.load(res)


def workspace_path(p):
    return os.path.abspath(p)


def run(operation, body):
    """Send an operation, keep its log in a file, print what matters of it,
    and return its result."""
    os.makedirs(OUT_DIR, exist_ok=True)
    log_path = None
    tail = []
    result = None
    log = None
    broken = None
    with request('POST', '/' + operation, body) as res:
        try:
            for raw in res:
                line = json.loads(raw)
                if 'log' in line:
                    if log is None:
                        log_path = os.path.join(OUT_DIR, time.strftime('%Y%m%d-%H%M%S') + '-' + operation + '.log')
                        # Line-buffered, so the file is as far as the run.
                        log = open(log_path, 'w', encoding='utf-8', buffering=1)
                    log.write(line['log'] + '\n')
                    if NOTABLE.search(line['log']):
                        print(line['log'], flush=True)
                    tail.append(line['log'])
                    del tail[:-TAIL]
                elif 'result' in line:
                    result = line['result']
        except (OSError, http.client.HTTPException) as e:
            broken = e
        finally:
            if log is not None:
                log.close()
    if result is None:
        reason = f' ({broken})' if broken else ''
        raise SystemExit(
            f'isotty-xcode: the gateway stopped answering before {operation} ended{reason}. '
            'The host went to sleep or offline, or its isotty daemon stopped; the host stops what it was running. '
            f'Run it again once the host is back. Log so far: {log_path}')
    if not result['ok']:
        print('--- last lines of the log ---')
        print('\n'.join(tail))
    if log_path:
        print(f'log: {log_path}')
    return result


def finish(result):
    if not result['ok']:
        raise SystemExit('isotty-xcode: ' + result.get('error', 'failed'))


def project_args(args):
    body = {}
    if args.project:
        body['project'] = workspace_path(args.project)
    if args.workspace:
        body['workspace'] = workspace_path(args.workspace)
    body['scheme'] = args.scheme
    if args.setting:
        body['settings'] = args.setting
    if args.xcconfig:
        body['xcconfig'] = workspace_path(args.xcconfig)
    return body


def print_bundles(result):
    for b in result.get('bundles') or []:
        print(f"  {b['path']}: {b['id']} {b['version']} ({b['build']})")


def cmd_status(args):
    status = get('/status')
    a = status['agreement']
    print(status['xcode'])
    print('allow: ' + ', '.join(a['allow']))
    print('destinations: ' + ', '.join(a['destinations']))
    print('devices: ' + (', '.join(a.get('devices') or []) or 'none'))
    print('teams: ' + (', '.join(a.get('teams') or []) or 'none'))
    print('simulators:')
    for runtime, devices in sorted(status['simulators'].get('devices', {}).items()):
        name = runtime.rsplit('.', 1)[-1]
        for d in devices:
            print(f"  {name}: {d['name']} ({d['state']})")


def cmd_devices(args):
    devices = get('/devices')['devices']
    if not devices:
        print('no device is paired with the host')
    for d in devices:
        mark = 'agreed' if d['agreed'] else 'not agreed'
        state = 'connected' if d['connected'] else 'not connected'
        print(f"{d['udid']}  {d['name']} ({d['model']}, {d['platform']}), {state}, {mark}")


def cmd_build(args):
    body = project_args(args)
    body['destination'] = args.destination
    finish(run('build', body))


def cmd_test(args):
    body = project_args(args)
    body['destination'] = args.destination
    if args.only_testing:
        body['only_testing'] = args.only_testing
    if args.skip_testing:
        body['skip_testing'] = args.skip_testing
    if args.test_plan:
        body['test_plan'] = args.test_plan
    if args.parallel_testing:
        body['parallel'] = args.parallel_testing
    if args.uninstall:
        body['uninstall'] = args.uninstall
    result = run('test', body)
    summary = result.get('summary')
    if summary:
        print(json.dumps(summary, indent=2, ensure_ascii=False))
    if result.get('attachments'):
        directory = os.path.join(OUT_DIR, result['run'])
        os.makedirs(directory, exist_ok=True)
        for name in result['attachments']:
            target = os.path.join(directory, name)
            with request('GET', '/attachments/' + result['run'] + '/' + urllib.parse.quote(name)) as res, open(target, 'wb') as f:
                f.write(res.read())
        print(f'attachments ({len(result["attachments"])}): {directory}')
    finish(result)


def cmd_install(args):
    body = project_args(args)
    body['device'] = args.device
    finish(run('install', body))


def cmd_archive(args):
    body = project_args(args)
    body['destination'] = args.destination
    result = run('archive', body)
    finish(result)
    print(f"archive: {result['archive']}")
    print_bundles(result)


def cmd_export(operation):
    def command(args):
        result = run(operation, {'archive': args.archive})
        print_bundles(result)
        finish(result)
    return command


def main():
    parser = argparse.ArgumentParser(prog='isotty-xcode', description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    sub = parser.add_subparsers(dest='command', required=True)
    sub.add_parser('status', help='the agreement, the host\'s Xcode and its simulators').set_defaults(func=cmd_status)
    sub.add_parser('devices', help='the devices paired with the host').set_defaults(func=cmd_devices)

    def project(p, destination=True):
        which = p.add_mutually_exclusive_group(required=True)
        which.add_argument('--project', help='the .xcodeproj, under /workspace')
        which.add_argument('--workspace', help='the .xcworkspace, under /workspace')
        p.add_argument('--scheme', required=True)
        if destination:
            p.add_argument('--destination', required=True, help='as xcodebuild takes it, such as "platform=iOS Simulator,name=iPhone 16"')
        p.add_argument('--setting', action='append', help='a build setting, KEY=VALUE (repeatable)')
        p.add_argument('--xcconfig', help='an .xcconfig under /workspace layered over the project\'s settings')
        return p

    project(sub.add_parser('build', help='build the scheme')).set_defaults(func=cmd_build)
    p = project(sub.add_parser('test', help='run the scheme\'s tests'))
    p.add_argument('--only-testing', action='append', help='Target, Target/Class or Target/Class/method (repeatable)')
    p.add_argument('--skip-testing', action='append', help='a test to leave out, as --only-testing names it (repeatable)')
    p.add_argument('--test-plan', help='the scheme\'s test plan to run')
    p.add_argument('--parallel-testing', choices=['yes', 'no'], help='run tests in parallel or not; the scheme decides when omitted')
    p.add_argument('--uninstall', action='append', metavar='BUNDLE_ID', help='take this app off the simulator before the test, for a first launch (repeatable)')
    p.set_defaults(func=cmd_test)
    p = project(sub.add_parser('install', help='build for a device and install the app on it'), destination=False)
    p.add_argument('--device', required=True, help='the device\'s UDID, as `isotty-xcode devices` lists it')
    p.set_defaults(func=cmd_install)
    project(sub.add_parser('archive', help='archive for a generic destination, such as generic/platform=iOS')).set_defaults(func=cmd_archive)
    for operation, text in (('validate', 'export an archive for App Store Connect on the host, which checks its signing'), ('upload', 'upload an archive to App Store Connect')):
        p = sub.add_parser(operation, help=text)
        p.add_argument('archive', help='the id `isotty-xcode archive` printed')
        p.set_defaults(func=cmd_export(operation))
    args = parser.parse_args()
    try:
        args.func(args)
    except KeyboardInterrupt:
        # Leaving drops the connection, and the gateway stops the run.
        raise SystemExit('isotty-xcode: stopped. The host stops what it was running; an upload runs to its end there.')


if __name__ == '__main__':
    main()
