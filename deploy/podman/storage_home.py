#!/usr/bin/env python3
"""Select an external deployment directory; stdout is reserved for the path."""
import json
import os
from pathlib import Path
import sys
import tempfile


def validate(value):
    if not value or not Path(value).is_absolute():
        raise ValueError('Enter an absolute directory path; blank input is not accepted.')
    path = Path(value).resolve()
    if any(c.isspace() or c in '\"\' %\\$`' for c in str(path)):
        raise ValueError('The directory must not contain whitespace, quotes, %, backslash, $ or backticks.')
    repository = Path(__file__).resolve().parents[2]
    if path == Path('/') or path.is_relative_to(repository):
        raise ValueError('Use a dedicated directory outside the source checkout, not the filesystem root.')
    return path


def select():
    explicit = os.environ.get('FNS_HOME')
    registry = Path(os.environ.get('XDG_CONFIG_HOME') or Path.home() / '.config') / 'fast-note-sync/deployment.json'
    if explicit:
        path = validate(explicit)
        path.mkdir(mode=0o700, parents=True, exist_ok=True)
        return path
    if registry.exists():
        path = validate(json.loads(registry.read_text())['data-directory'])
        if not path.is_dir():
            raise ValueError('Saved deployment directory is missing; check the disk or mount before continuing.')
        return path
    print('Persistent data directory (absolute path; no default). For an existing deployment, enter its current directory; this does not move data:', file=sys.stderr)
    path = validate(input().strip())
    path.mkdir(mode=0o700, parents=True, exist_ok=True)
    # Verify actual write access before saving the selection.
    with tempfile.TemporaryFile(dir=path):
        pass
    registry.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
    temporary = None
    try:
        with tempfile.NamedTemporaryFile(mode='w', dir=registry.parent, delete=False) as out:
            temporary = Path(out.name)
            os.fchmod(out.fileno(), 0o600)
            json.dump({'data-directory': str(path)}, out)
        temporary.replace(registry)
    finally:
        if temporary is not None:
            temporary.unlink(missing_ok=True)
    print('Persistent directory selection saved for this account.', file=sys.stderr)
    return path


if __name__ == '__main__':
    os.umask(0o077)
    try:
        print(select())
    except (EOFError, KeyboardInterrupt):
        sys.exit('Directory selection cancelled; no selection was saved.')
    except (OSError, ValueError, KeyError) as error:
        sys.exit(f'Cannot select persistent directory: {error}')
