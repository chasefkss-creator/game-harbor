"""User-initiated public release lookup. Never fetch or execute an installer."""
import json
import re
import urllib.request

REPO = "chasefkss-creator/game-harbor"
TAGS = re.compile(r"(?:windows-host-)?v([0-9]{1,5}\.[0-9]{1,5}\.[0-9]{1,5})(?:-preview\.([1-9][0-9]{0,4}))?")
LIMIT = 4 << 20


def candidates(rows):
    if not isinstance(rows, list):
        raise ValueError
    tags = []
    for row in rows:
        if not isinstance(row, dict) or row.get("draft") is not False:
            continue
        tag = row.get("tag_name")
        match = isinstance(tag, str) and TAGS.fullmatch(tag)
        if not match or (not match[2] and row.get("prerelease") is not False):
            continue
        expected = "Game-Harbor-Lighthouse-" + ("Preview-" + match[2] if match[2] else match[1]) + "-linux-x64.zip"
        names = {a["name"] for a in row.get("assets", []) if isinstance(a, dict)
                 and isinstance(a.get("name"), str) and a.get("state") == "uploaded" and a.get("size", 0) > 0}
        if expected in names and "SHA256SUMS" in names:
            tags.append(tag)
    return dict(tags=tags)


class _FixedOrigin(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *args):
        return None


def check():
    try:
        with urllib.request.build_opener(_FixedOrigin()).open(
                f"https://api.github.com/repos/{REPO}/releases?per_page=100", timeout=8) as response:
            data = response.read(LIMIT + 1)
        if len(data) <= LIMIT:
            return candidates(json.loads(data))
    except (ValueError, OSError, TypeError, RecursionError):
        pass
    raise ValueError("Unable to check GitHub releases. Try again later.")


def preference(root, body):
    """Only explicit opt-in permits the dashboard to check at startup."""
    from access import write
    path = root / "release-notices.json"
    choices = ("off", "preview", "stable")
    if body == {}:
        try:
            if not path.is_symlink() and path.is_file() and path.stat().st_size <= 64:
                value = json.loads(path.read_bytes())
                if value in choices:
                    return {"channel": value}
        except (OSError, ValueError, RecursionError):
            pass
        return {"channel": "off"}
    if not isinstance(body, dict) or set(body) != {"channel"} or body["channel"] not in choices:
        raise ValueError("Choose a release notification setting.")
    write(path, json.dumps(body["channel"]))
    return body
