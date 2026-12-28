"""Only worlds owned by this installation can be selected."""
def worlds():
    return []


def lookup(*args, **kwargs):
    raise ValueError("Choose a world backed up by this host.")


restore = lookup
