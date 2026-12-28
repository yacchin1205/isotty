# How a command of this VM asks the host. This part is the same in every
# command: isotty puts it in where the command's own file marks the place
# for it. The command says before that mark who it is:
#   NAME   its own name, which begins what it says: 'isotty-aws'
#   HOST   what of the host it asks, with where: 'the AWS credentials gateway at http://...'
#   KEEP   what to do while the host cannot be reached
import json
import urllib.error
import urllib.parse
import urllib.request


class Refused(Exception):
    """The host, or the service behind it, did not do what was asked."""

    def __init__(self, code, message):
        super().__init__(message)
        self.code = code
        self.message = message


class Unreachable(Exception):
    """The host could not be reached: nothing was asked of it."""

    def __init__(self, reason):
        super().__init__(str(reason))
        self.reason = reason


class Unanswered(Exception):
    """The host was asked, and its answer did not come, or not all of it."""

    def __init__(self, reason):
        super().__init__(str(reason))
        self.reason = reason


def connect(method, url, params=None, body=None, headers=None, timeout=60, describe=None, safe=''):
    """Asks the host and returns its answer still open, to be read piece by piece.

    params without a value are left out, with the characters of safe
    written as they are, and a body is sent as JSON.
    describe(code, payload) words a refusal the service behind the host
    made in a shape of its own, or returns None for one it does not know.
    """
    if params:
        query = urllib.parse.urlencode({k: v for k, v in params.items() if v is not None}, doseq=True, safe=safe)
        if query:
            url += ('&' if '?' in url else '?') + query
    headers = dict(headers or {})
    data = None
    if body is not None:
        data = json.dumps(body).encode()
        headers['content-type'] = 'application/json'
    request = urllib.request.Request(url, data=data, headers=headers, method=method)
    try:
        return urllib.request.urlopen(request, timeout=timeout)
    except urllib.error.HTTPError as e:
        raise Refused(e.code, refusal(e, describe)) from None
    except urllib.error.URLError as e:
        # No connection was made, or the request did not go out.
        raise Unreachable(e.reason) from None
    except OSError as e:
        # The request went out, and no answer came in time.
        raise Unanswered(e) from None


def fetch(method, url, **how):
    """Asks the host and returns the whole of what it answered, with the answer's type."""
    with connect(method, url, **how) as response:
        try:
            return response.read(), response.headers.get_content_type()
        except OSError as e:
            raise Unanswered(e) from None


def refusal(e, describe):
    content = e.read()
    if e.headers.get_content_type() != 'application/json':
        return f"HTTP {e.code}: {content.decode(errors='replace').strip()}"
    payload = json.loads(content)
    if describe is not None:
        described = describe(e.code, payload)
        if described is not None:
            return described
    if isinstance(payload, dict) and isinstance(payload.get('error'), str):
        return payload['error']
    return f"HTTP {e.code}: {content.decode(errors='replace').strip()}"


def ask(method, url, **how):
    """Asks the host and returns its answer read as JSON, None for no answer."""
    content, _ = fetch(method, url, **how)
    return json.loads(content) if content else None


def run_main(main):
    """Runs the command, and says in its own name what kept it from its work."""
    try:
        main()
    except Refused as e:
        raise SystemExit(f'{NAME}: {e.message}')
    except Unreachable as e:
        raise SystemExit(f'{NAME}: {HOST} is not reachable ({e.reason}). '
                         'The host is asleep or offline, or its isotty daemon is not running; nothing is queued. '
                         + KEEP)
    except Unanswered as e:
        # Not the words for a host out of reach: this may have been done.
        raise SystemExit(f'{NAME}: {HOST} was asked and did not answer ({e.reason}). '
                         'What was asked may have been done all the same: look at what is there before asking again, '
                         'and tell the human.')
