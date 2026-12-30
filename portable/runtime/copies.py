"""Backup copies of a hosted world: how big each is, and which ones are pinned.

A pin is an empty file beside the copy, so it survives restarts and travels with
the world folder. Pinned copies are never rotated out.
"""
import functools
import os
import re
import shutil

MAX_PINNED = 10
STAMP = re.compile('[0-9]{15,21}')


@functools.lru_cache(maxsize=2048)
def _size(path, stamp):
    total = 0
    for folder, _, files in os.walk(path):
        for name in files:
            try:
                total += os.lstat(os.path.join(folder, name)).st_size
            except OSError:
                pass
    return total


def size(path):
    """Bytes in one copy. A finished copy never changes, so this is worked out once."""
    try:
        return _size(os.fspath(path), os.stat(path).st_mtime_ns)
    except OSError:
        return 0


def marker(base, key):
    return base/(key+'.pinned')


def unproven(base, key):
    """Marks a copy of a world whose server did not shut down cleanly."""
    return base/(key+'.unproven')


def manual(base, key):
    """Marks a copy someone asked for. Clean-up never removes it."""
    return base/(key+'.manual')


def retire(base, key):
    """Remove an old copy, unless it was pinned while we were deciding.

    Moving it out first means a half-removed copy is never listed, and a pin made
    from another process in between brings it back.
    """
    gone = base/('.removed-'+key)
    (base/key).rename(gone)
    if pinned(base, key) or manual(base, key).exists():
        gone.rename(base/key)
        return
    shutil.rmtree(gone)
    unproven(base, key).unlink(missing_ok=True)


def pinned(base, key):
    return marker(base, key).is_file()


def pin(base, key, on):
    if not isinstance(key, str) or not STAMP.fullmatch(key) or not (base/key).is_dir() or (base/key).is_symlink():
        raise ValueError('Backup unavailable.')
    if not on:
        marker(base, key).unlink(missing_ok=True)
        return
    others = [p for p in base.glob('*.pinned') if p.name != key+'.pinned' and (base/p.stem).is_dir()]
    if len(others) >= MAX_PINNED:
        raise ValueError(f'Unpin a save first. Each world keeps up to {MAX_PINNED} pinned saves.')
    marker(base, key).touch(mode=0o600)
    if not (base/key).is_dir():  # Cleaned up a moment ago.
        marker(base, key).unlink(missing_ok=True)
        raise ValueError('Backup unavailable.')


def describe(base, keys):
    return [dict(id=key, bytes=size(base/key), pinned=pinned(base, key)) for key in keys]
