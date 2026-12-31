#!/usr/bin/python3
"""Ask the host to open a URL, or a file of this workspace, for the human,
and read the comments the human left on files shown that way.

http and https URLs open in the human's browser. A path under the workspace
opens the host's synced copy of that file in a viewer where the human can
comment on a line, a block, a spot of an image, a notebook's cell or
output, or the file as a whole. The
gateway is there while the host is reachable. Exit status and stderr carry the
reason when nothing opened.

The comments come back through the sync, as .isotty/reviews/<path>.jsonl
under the workspace, and what the human wrote on a file by hand as pictures
under .isotty/handwriting/<path>/; `isotty-open reviews` lists both.
"""
import glob
import hashlib
import json
import os
import sys
import urllib.parse

GATEWAY = 'http://127.0.0.1:__ISOTTY_GATEWAY_PORT__'
NAME = 'isotty-open'
HOST = 'the opener at ' + GATEWAY + '/open'
KEEP = 'Give the URL or path to the human instead.'

REVIEWS = os.path.join('.isotty', 'reviews')
HANDWRITING = os.path.join('.isotty', 'handwriting')

# __ISOTTY_CLIENT__


def open_target(target):
    if urllib.parse.urlsplit(target).scheme.lower() in ('http', 'https'):
        body = {'url': target}
    else:
        body = {'path': os.path.abspath(target)}
    fetch('POST', GATEWAY + '/open', body=body)


def workspace_of(path):
    """The workspace holding path: the nearest directory up from it with an
    .isotty directory, which is where the sync puts the comments."""
    here = os.path.abspath(path)
    while True:
        if os.path.isdir(os.path.join(here, '.isotty')):
            return here
        parent = os.path.dirname(here)
        if parent == here:
            raise SystemExit(f'isotty-open: {path} is not under a workspace with an .isotty directory')
        here = parent


def file_sha256(path):
    digest = hashlib.sha256()
    try:
        with open(path, 'rb') as f:
            for chunk in iter(lambda: f.read(1 << 20), b''):
                digest.update(chunk)
    except OSError:
        return None
    return 'sha256:' + digest.hexdigest()


def lines_of(anchor):
    a, b = anchor['lines']
    return f'L{a}' if a == b else f'L{a}-{b}'


def where(anchor):
    if 'cell' in anchor:
        place = f"cell {anchor['cell']}"
        if 'output' in anchor:
            place += f" output {anchor['output']}"
        if 'lines' in anchor:
            place += ' ' + lines_of(anchor)
        return place
    if 'lines' in anchor:
        return lines_of(anchor)
    if 'page' in anchor:
        return f"page {anchor['page']} " + where({k: v for k, v in anchor.items() if k not in ('page', 'quote')})
    if 'point' in anchor:
        return '({:.0%}, {:.0%})'.format(*anchor['point'])
    if 'rect' in anchor:
        x, y, w, h = anchor['rect']
        return f'area ({x:.0%}, {y:.0%}) {w:.0%}x{h:.0%}'
    if 'time' in anchor:
        minutes, seconds = divmod(anchor['time'], 60)
        return f'at {int(minutes)}:{seconds:04.1f}'
    return 'whole file'


def kept(root, rel):
    """What the host keeps of one file under root, one a line."""
    try:
        with open(os.path.join(root, rel + '.jsonl'), encoding='utf-8') as f:
            return [json.loads(line) for line in f if line.strip()]
    except FileNotFoundError:
        return []


def cmd_reviews(args):
    show_all = '--all' in args
    paths = [a for a in args if a != '--all']
    if len(paths) > 1:
        raise SystemExit('usage: isotty-open reviews [--all] [PATH]')
    workspace = workspace_of(paths[0] if paths else os.getcwd())
    roots = [os.path.join(workspace, REVIEWS), os.path.join(workspace, HANDWRITING)]
    if paths:
        rels = [os.path.relpath(os.path.abspath(paths[0]), workspace)]
    else:
        # A directory may be named like a list: the pictures of a file
        # whose own name ends so.
        rels = sorted({
            os.path.relpath(record, root)[:-len('.jsonl')]
            for root in roots
            for record in glob.glob(os.path.join(root, '**', '*.jsonl'), recursive=True)
            if os.path.isfile(record)
        })
    shown = hidden = pictures = 0
    for rel in rels:
        comments = [c for c in kept(roots[0], rel) if show_all or not c.get('resolved')]
        hidden += len(kept(roots[0], rel)) - len(comments)
        written = kept(roots[1], rel)
        if not comments and not written:
            continue
        print(rel)
        current = file_sha256(os.path.join(workspace, rel))

        def notes_of(one):
            notes = ['resolved'] if one.get('resolved') else []
            if current is None:
                notes.append('file is gone')
            elif one.get('file_sha256') != current:
                notes.append('file changed since')
            return '  [' + '; '.join(notes) + ']' if notes else ''

        for comment in comments:
            shown += 1
            anchor = comment.get('anchor', {})
            head = f"  {where(anchor)}  {comment.get('at', '')}"
            if anchor.get('quote'):
                head += '  "' + anchor['quote'] + '"'
            print(head + notes_of(comment))
            for line in comment.get('body', '').split('\n'):
                print('    ' + line)
        # What the human wrote by hand is a picture: a part of the file as
        # they saw it, with their writing on it, to be read as an image.
        for one in written:
            pictures += 1
            print(f"  written by hand  {one.get('at', '')}" + notes_of(one))
            print('    ' + os.path.join(roots[1], rel, one['id'] + '.jpg'))
    summary = f'{shown} comment{"s" if shown != 1 else ""}'
    if pictures:
        summary += f'; {pictures} picture{"s" if pictures != 1 else ""} written by hand'
    if hidden:
        summary += f'; {hidden} resolved not shown (--all shows them)'
    print(summary, file=sys.stderr)


def main():
    if len(sys.argv) >= 2 and sys.argv[1] == 'reviews':
        cmd_reviews(sys.argv[2:])
        return
    if len(sys.argv) != 2:
        raise SystemExit('usage: isotty-open URL|PATH\n       isotty-open reviews [--all] [PATH]')
    open_target(sys.argv[1])


if __name__ == '__main__':
    run_main(main)
