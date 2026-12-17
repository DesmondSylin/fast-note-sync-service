#!/usr/bin/env python3
"""Configure the built-in Tunnel without placing credentials in argv or output."""
import getpass
import os
from pathlib import Path
import sys
import tempfile
from urllib.parse import urlsplit
import warnings

import yaml


def configure(root):
    repository = Path(__file__).resolve().parents[2]
    if root.resolve().is_relative_to(repository):
        raise ValueError('Deployment configuration must be outside the source checkout.')
    path = root / 'config/config.yaml'
    original = path.read_bytes()
    data = yaml.safe_load(original)
    if not isinstance(data, dict) or not isinstance(data.get('server'), dict):
        raise ValueError('Invalid service configuration.')
    if not isinstance(data.get('cloudflare', {}), dict):
        raise ValueError('Invalid Tunnel configuration.')
    # Always prompt again; never display a previous private hostname or token.
    url = input('Your public HTTPS URL (for example https://notes.example.com): ').strip()
    parsed = urlsplit(url)
    if (parsed.scheme != 'https' or not parsed.hostname or parsed.username is not None
            or parsed.password is not None or parsed.path not in ('', '/')
            or parsed.query or parsed.fragment or parsed.port not in (None, 443)
            or any(c.isspace() or ord(c) < 32 for c in url)):
        raise ValueError('Enter an HTTPS origin without credentials, path, query or fragment.')
    # Refuse getpass's echoing fallback when no secure terminal is available.
    with warnings.catch_warnings():
        warnings.simplefilter('error', getpass.GetPassWarning)
        token = getpass.getpass('Your Cloudflare Tunnel token (hidden): ').strip()
    if not token or any(c.isspace() or ord(c) < 32 for c in token):
        raise ValueError('A non-empty token without whitespace is required; paste only the token.')
    data['server']['ext-api-url'] = url.rstrip('/')
    data.setdefault('cloudflare', {}).update(enabled=True, token=token, **{'log-enabled': False})
    rendered = yaml.safe_dump(data, allow_unicode=True, sort_keys=False)
    if yaml.safe_load(original) == data:
        print('Configuration unchanged. Restart the service if these settings have not been applied yet.')
        return
    # Prepare the replacement before backing up; interruption leaves the old file intact.
    temporary = None
    try:
        with tempfile.NamedTemporaryFile(mode='w', dir=path.parent, prefix='.tunnel-', delete=False) as out:
            temporary = Path(out.name)
            os.fchmod(out.fileno(), 0o600)
            out.write(rendered)
            out.flush()
            os.fsync(out.fileno())
        backups = root / 'backups'
        backups.mkdir(mode=0o700, exist_ok=True)
        with tempfile.NamedTemporaryFile(dir=backups, prefix='config-before-tunnel-', suffix='.yaml', delete=False) as backup:
            os.fchmod(backup.fileno(), 0o600)
            backup.write(original)
            backup.flush()
            os.fsync(backup.fileno())
        temporary.replace(path)
    finally:
        if temporary is not None:
            temporary.unlink(missing_ok=True)
    print('Tunnel settings saved with a private configuration backup. No service restart was performed.')
    print('Run ./service.sh restart using the same deployment account to apply them.')
    print('Set the Cloudflare route origin to HTTP http://127.0.0.1:9000 (inside the service container).')


def main():
    os.umask(0o077)
    try:
        configure(Path(sys.argv[1]))
    except (KeyboardInterrupt, EOFError):
        print('\nCancelled; configuration was not changed.', file=sys.stderr)
        return 1
    except Exception:
        # Parser and filesystem errors can contain private configuration fragments.
        print('Tunnel configuration failed. Check the existing YAML, HTTPS URL, token, terminal and file permissions. Details suppressed to protect secrets.', file=sys.stderr)
        return 1
    return 0


if __name__ == '__main__':
    sys.exit(main())
