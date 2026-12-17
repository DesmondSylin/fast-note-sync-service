#!/usr/bin/env python3
"""Account-scoped uninstall. Never prints configuration contents or tool stderr."""
import fcntl
import getpass
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys

from storage_home import validate

UNIT = 'fast-note-sync'


def run(*args):
    return subprocess.run(args, capture_output=True, text=True)


def checked(*args):
    result = run(*args)
    if result.returncode:
        raise RuntimeError(f'{args[0]} {args[1]} failed; raw output suppressed to protect private settings.')
    return result.stdout


def exists(kind, name):
    result = run('podman', kind, 'exists', name)
    if result.returncode not in (0, 1):
        raise RuntimeError('Cannot query Podman; no absence was assumed.')
    return result.returncode == 0


def deletion_safe(root):
    protected = [Path.home().resolve(), Path.cwd().resolve(), Path(__file__).resolve().parents[2]]
    if any(p == root or p.is_relative_to(root) for p in protected) or len(root.parts) < 3:
        raise RuntimeError('Refusing to delete a home, source, working directory or broad system directory.')
    # rmtree does not follow child symlinks; mounted filesystems must be kept intact.
    for base, dirs, _ in os.walk(root, followlinks=False):
        if os.path.ismount(base) or any(os.path.ismount(Path(base) / d) for d in dirs):
            raise RuntimeError('Data directory contains a mount point; remove data manually after unmounting.')


def remove_data(root):
    # Keep the ownership record until everything else is removed, so partial
    # filesystem failures can be retried without losing deployment identity.
    for child in root.iterdir():
        if child.name in ('deployment.json', 'deploy.lock'):
            continue
        if child.is_dir() and not child.is_symlink():
            shutil.rmtree(child)
        else:
            child.unlink()
    (root / 'deploy.lock').unlink(missing_ok=True)
    (root / 'deployment.json').unlink()
    root.rmdir()


def uninstall():
    report = []
    root = None
    lock = None
    image = None
    image_removed = False
    runtime_removed = False
    try:
        registry = Path(os.environ.get('XDG_CONFIG_HOME') or Path.home() / '.config') / 'fast-note-sync/deployment.json'
        selected = os.environ.get('FNS_HOME')
        if not selected and registry.exists():
            selected = json.loads(registry.read_text())['data-directory']
        if not selected:
            selected = input('Current persistent directory (absolute path; no default): ').strip()
        if Path(selected).is_symlink():
            raise RuntimeError('Refusing a symlink as the data directory.')
        root = validate(selected)
        quadlet = Path.home() / '.config/containers/systemd' / f'{UNIT}.container'
        metadata = root / 'deployment.json'
        if root.exists():
            lock = (root / 'deploy.lock').open('a')
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        if metadata.exists():
            image = json.loads(metadata.read_text())['image']
            if not re.fullmatch(r'(sha256:)?[0-9a-f]{64}', image):
                raise RuntimeError('Invalid deployment image record.')
        if quadlet.is_symlink():
            raise RuntimeError('Refusing a symlinked Quadlet.')
        if quadlet.exists():
            lines = quadlet.read_text().splitlines()
            required = {f'ContainerName={UNIT}', f'Image={image}',
                        f'Volume={root}/config:/fast-note-sync/config',
                        f'Volume={root}/storage:/fast-note-sync/storage'}
            if not image or not required.issubset(lines):
                raise RuntimeError('Quadlet does not match this deployment; refusing to remove it.')
        container = exists('container', UNIT)
        if container:
            info = json.loads(checked('podman', 'inspect', UNIT))[0]
            mounts = {m['Destination']: str(Path(m['Source']).resolve()) for m in info['Mounts']}
            if (not image or info['Image'].removeprefix('sha256:') != image.removeprefix('sha256:')
                    or mounts.get('/fast-note-sync/config') != str(root / 'config')
                    or mounts.get('/fast-note-sync/storage') != str(root / 'storage')):
                raise RuntimeError('Same-name container belongs to another deployment; refusing to remove it.')
        result = run('systemctl', '--user', 'show', f'{UNIT}.service', '-p', 'LoadState', '-p', 'SourcePath')
        state = result.stdout
        properties = dict(line.split('=', 1) for line in state.splitlines() if '=' in line)
        if result.returncode and properties.get('LoadState') != 'not-found':
            raise RuntimeError('Cannot query user systemd; service absence was not assumed.')
        if 'LoadState' not in properties:
            raise RuntimeError('Missing systemd load state; refusing removal.')
        loaded = properties.get('LoadState') != 'not-found'
        if loaded and properties.get('SourcePath') != str(quadlet):
            raise RuntimeError('Same-name systemd service is not the expected Quadlet; refusing to stop it.')
        print(f'Account: {getpass.getuser()}\nService/container: {UNIT}\nData directory: {root}')
        print('Only this deployment will be removed. External PostgreSQL and Cloudflare resources are retained.')
        delete_data = input('Delete the entire data directory, including config, notes, attachments and backups? [y/N]: ').strip().lower() == 'y'
        if delete_data and root.exists():
            if not metadata.exists():
                raise RuntimeError('No deployment ownership record; refusing recursive data deletion.')
            deletion_safe(root)
            if input('Type the full data directory to confirm deletion: ').strip() != str(root):
                raise RuntimeError('Directory confirmation did not match; nothing was removed.')
        delete_image = input('Remove the deployed image if no other container uses it? [y/N]: ').strip().lower() == 'y'
        if input('Type UNINSTALL to proceed: ').strip() != 'UNINSTALL':
            report.append('Cancelled: no service, container, image or data was removed.')
            return 0
        if loaded:
            checked('systemctl', '--user', 'stop', f'{UNIT}.service')
            report.append('Stopped: systemd service.')
        if quadlet.exists():
            quadlet.unlink()
            report.append('Removed: Quadlet startup definition.')
        else:
            report.append('Already absent: Quadlet startup definition.')
        checked('systemctl', '--user', 'daemon-reload')
        # Stop any remaining owned container before non-force removal.
        if exists('container', UNIT):
            checked('podman', 'stop', UNIT)
            checked('podman', 'rm', UNIT)
            report.append('Removed: service container and its built-in Tunnel process.')
        else:
            report.append('Absent: service container (including automatic systemd removal).')
        runtime_removed = True
        if delete_image and image:
            if not exists('image', image):
                report.append('Already absent: deployed image.')
                image_removed = True
            elif checked('podman', 'ps', '-a', '--filter', f'ancestor={image}', '--format', '{{.ID}}').strip():
                report.append('Retained: deployed image is still used by another container.')
            else:
                result = run('podman', 'rmi', image)
                if result.returncode:
                    report.append('Failed: image removal; image retained. No force removal was attempted.')
                    return 1
                image_removed = True
                report.append('Removed: deployed image.')
        if delete_data:
            if root.exists():
                deletion_safe(root)
                remove_data(root)
                report.append('Removed: entire persistent directory, including its backups and secrets.')
            if registry.exists() and validate(json.loads(registry.read_text())['data-directory']) == root:
                registry.unlink()
                report.append('Removed: matching saved directory selection.')
        return 0
    except (EOFError, KeyboardInterrupt):
        report.append('Interrupted: completed actions are listed; remaining items were not removed.')
        return 1
    except Exception as error:
        # JSON/filesystem/tool errors may contain private data; never print raw details.
        if isinstance(error, RuntimeError):
            report.append(f'Failed: {error}')
        else:
            report.append(f'Failed: {type(error).__name__}; check permissions, deployment records or concurrent operations. Private details suppressed.')
        return 1
    finally:
        if lock is not None:
            lock.close()
        print('\nUninstall result:')
        for line in report:
            print(f'- {line}')
        print('\nNot removed / remaining:')
        if not runtime_removed:
            print('- Service/container removal is incomplete or unverified; inspect the results above before retrying.')
        if 'quadlet' in locals():
            print(f'- Quadlet startup definition: {"retained" if quadlet.exists() else "absent"}.')
        if root is not None:
            print(f'- Persistent directory: {root} — {"retained (or partially removed after failure)" if root.exists() else "absent"}.')
        if not image_removed:
            print('- Deployed image: retained unless already absent; removal was not confirmed.')
        if 'registry' in locals():
            print(f'- Saved directory selection: {"retained" if registry.exists() else "absent"}.')
        print('- External PostgreSQL database and role, including all database records.')
        print('- Cloudflare Tunnel, DNS and hostname routes (delete in your own Cloudflare account if no longer needed).')
        print('- Linux account, linger, Podman/system packages, checkout and other services/containers/networks/volumes.')
        print('- Other image versions/build cache, system journal and backups outside the persistent directory.')
        print('- If data was retained, configuration and backups still contain credentials; keep them private.')


if __name__ == '__main__':
    os.umask(0o077)
    sys.exit(uninstall())
