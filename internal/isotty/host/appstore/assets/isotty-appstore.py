#!/usr/bin/python3
"""Read App Store Connect for the apps the human named for this project,
through the IsoTTY relay.

The relay runs in the host's isotty daemon and is reachable only while
the host is awake and online. It reads the versions and the builds of the
apps pinned in .isotty/appstore.yaml with the API key kept on the host,
read only: nothing is created, changed or submitted. The key is not in
this VM. What the human told App Review for a version is filtered on the
host: names, e-mail addresses, phone numbers, secrets, IP addresses and
domain names in it are [name], [email], [phone], [secret], [ip] and
[domain], and the words the human hid are [hidden]. Unless the human
approved the app in advance, they review that answer on the host before
it comes back.
"""
import argparse
import json
import sys
import urllib.error
import urllib.parse
import urllib.request

RELAY = 'http://127.0.0.1:__ISOTTY_GATEWAY_PORT__/appstore'

UNREACHABLE = (
    'isotty-appstore: the relay at {relay} is not reachable ({reason}). '
    'The host is asleep or offline, or its isotty daemon is not running; nothing is queued. '
    'Retry once the host is back, and tell the human.'
)

PLATFORMS = ['ios', 'macos', 'tvos', 'visionos']


# A read may wait this long on the host for the human's review.
REVIEW_WAIT = 600


def api(path, params=None):
    url = RELAY + path
    if params:
        url += '?' + urllib.parse.urlencode({k: v for k, v in params.items() if v is not None})
    try:
        with urllib.request.urlopen(urllib.request.Request(url), timeout=REVIEW_WAIT + 60) as res:
            return json.loads(res.read())
    except urllib.error.HTTPError as e:
        raise SystemExit('isotty-appstore: ' + describe_http_error(e))
    except urllib.error.URLError as e:
        raise SystemExit(UNREACHABLE.format(relay=RELAY, reason=e.reason))


def describe_http_error(e):
    content = e.read()
    if e.headers.get_content_type() == 'application/json':
        error = json.loads(content).get('error')
        if isinstance(error, str):
            return error
    return f"HTTP {e.code}: {content.decode(errors='replace').strip()}"


def apps():
    return [app['bundle'] for app in api('/status')['apps']]


def resolve_app(args):
    """The app the command is about: the one named, or the only one."""
    if args.app:
        return args.app
    names = apps()
    if len(names) == 1:
        return names[0]
    raise SystemExit('isotty-appstore: several apps are named for this VM; pass --app with one of: ' + ', '.join(names))


def app_path(args, tail):
    return '/' + urllib.parse.quote(resolve_app(args), safe='') + tail


def show(args, answer, render):
    if args.json:
        json.dump(answer, sys.stdout, ensure_ascii=False, indent=2)
        print()
    else:
        render(answer)


def cmd_status(_args):
    status = api('/status')
    print('apps:')
    for app in status['apps']:
        review = 'review-notes waits until the human approves it in `isotty review` on the host' if app['review'] else 'none'
        print(f"  {app['bundle']}  review: {review}")
    print('read only: versions, version, build, reviews, review-notes')


def version_line(v):
    return f"{v['platform']}\t{v['version']}\t{v['state']}\t{v.get('created', '-')}"


def cmd_versions(args):
    def render(answer):
        for v in answer['versions']:
            print(version_line(v))
    show(args, api(app_path(args, '/versions'), {'platform': args.platform}), render)


def print_build(build):
    line = f"build {build['number']}: {build['processing_state']}"
    if build.get('uploaded'):
        line += f", uploaded {build['uploaded']}"
    if build['expired']:
        line += ', expired'
    elif build.get('expires'):
        line += f", expires {build['expires']}"
    if build.get('audience'):
        line += f", {build['audience']}"
    print(line)


def review_text(review):
    if review is None:
        return 'none'
    return review['state'] + (f" (submitted {review['submitted']})" if review.get('submitted') else '')


def cmd_version(args):
    def render(v):
        print(f"{v['platform']} {v['version']}: {v['state']}")
        if v.get('release_type'):
            print(f"release: {v['release_type']}" + (f", not before {v['earliest_release']}" if v.get('earliest_release') else ''))
        if v.get('created'):
            print(f"created: {v['created']}")
        if v['build'] is None:
            print('build: none attached')
        else:
            print_build(v['build'])
        print(f"review: {review_text(v['review'])}")
        for loc in v['whats_new']:
            print(f"\n== What's New, {loc['locale']}")
            print(loc['whats_new'] if loc['whats_new'] else '(empty)')
    show(args, api(app_path(args, '/version'), {'platform': args.platform, 'version': args.version}), render)


def cmd_build(args):
    def render(b):
        print(f"{b['platform']} {b['version']} ({b['number']})")
        print_build(b)
        tf = b['testflight']
        if tf is None:
            print('TestFlight: nothing yet')
        else:
            print(f"TestFlight internal: {tf['internal'] or '-'}")
            print(f"TestFlight external: {tf['external'] or '-'}")
            print(f"beta review: {review_text(tf['beta_review'])}")
        if b['beta_groups']:
            print('beta groups:')
            for group in b['beta_groups']:
                print(f"  {group['name']}" + (' (internal)' if group['internal'] else ' (external)'))
        else:
            print('beta groups: none')
        store = b['app_store_version']
        if store is None:
            print('App Store version: not attached to one')
        else:
            print(f"App Store version: {store['version']}, {store['state']}")
    show(args, api(app_path(args, '/build'), {'platform': args.platform, 'version': args.version, 'build': args.build}), render)


def cmd_reviews(args):
    def render(answer):
        for s in answer['submissions']:
            print(f"{s['platform']}\t{s.get('version', '-')}\t{s['state']}\t{s.get('submitted', 'not submitted')}")
            for item in s['items']:
                print(f"    {item['kind']}" + (f" {item['version']}" if item.get('version') else '') + f": {item['state']}")
        if answer['total'] > len(answer['submissions']):
            print(f"{len(answer['submissions'])} of {answer['total']} submissions, the newest; --limit {answer['total']} for all")
    show(args, api(app_path(args, '/reviews'), {'platform': args.platform, 'limit': args.limit}), render)


def cmd_review_notes(args):
    def render(n):
        print(f"{n['platform']} {n['version']}: {n['state']}")
        print(f"demo account: {'required' if n['demo_account_required'] else 'not required'}, {'set' if n['demo_account_set'] else 'not set'}")
        print(f"contact: {'set' if n['contact_set'] else 'not set'}")
        for a in n['attachments']:
            print(f"attachment: {a['name']} ({a['size']} bytes)")
        print('\n== Notes for App Review')
        print(n['notes'] if n['notes'] else '(empty)')
    show(args, api(app_path(args, '/review-notes'), {'platform': args.platform, 'version': args.version}), render)


def main():
    parser = argparse.ArgumentParser(prog='isotty-appstore', description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    sub = parser.add_subparsers(dest='command', required=True)

    app_parent = argparse.ArgumentParser(add_help=False)
    app_parent.add_argument('--app', help='bundle id; needed when several apps are named for this VM')
    app_parent.add_argument('--json', action='store_true', help='print the answer as JSON')

    sub.add_parser('status', help='the apps named for this VM').set_defaults(func=cmd_status)

    p = sub.add_parser('versions', parents=[app_parent], help='the versions of the app on the App Store and their states, the newest first')
    p.add_argument('--platform', choices=PLATFORMS)
    p.set_defaults(func=cmd_versions)

    p = sub.add_parser('version', parents=[app_parent],
                       help="one version: its state, its What's New in each language, the build attached and where its review stands")
    p.add_argument('version', nargs='?', help='the version, such as 2026.12.15; without it, the one on the store now')
    p.add_argument('--platform', choices=PLATFORMS, required=True)
    p.set_defaults(func=cmd_version)

    p = sub.add_parser('build', parents=[app_parent],
                       help='one uploaded build: its processing, where it stands in TestFlight and the App Store version it is attached to')
    p.add_argument('version', help='the version the build is of, such as 2026.12.15')
    p.add_argument('build', help='the build number, such as 2026121501')
    p.add_argument('--platform', choices=PLATFORMS, required=True)
    p.set_defaults(func=cmd_build)

    p = sub.add_parser('reviews', parents=[app_parent],
                       help='the submissions to App Review, the newest first: state, date, and what each held and how it fared')
    p.add_argument('--platform', choices=PLATFORMS)
    p.add_argument('--limit', type=int, help='how many of the newest to read; 20 when omitted')
    p.set_defaults(func=cmd_reviews)

    p = sub.add_parser('review-notes', parents=[app_parent],
                       help='what the human told App Review for a version: the notes, whether a demo account and a contact were given, the attachments')
    p.add_argument('version', help='the version, such as 2026.10.7')
    p.add_argument('--platform', choices=PLATFORMS, required=True)
    p.set_defaults(func=cmd_review_notes)

    args = parser.parse_args()
    args.func(args)


if __name__ == '__main__':
    main()
