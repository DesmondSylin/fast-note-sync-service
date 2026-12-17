"""Uninstall boundaries with fake Podman/systemd and disposable files."""
import contextlib
import fcntl
import io
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch

import uninstall

IMAGE = 'a' * 64


class UninstallTest(unittest.TestCase):
    def setUp(self):
        td = tempfile.TemporaryDirectory()
        self.addCleanup(td.cleanup)
        self.home = Path(td.name).resolve()
        self.root = self.home / 'data'
        self.root.mkdir()
        (self.root / 'deployment.json').write_text(json.dumps({'image': IMAGE}))
        (self.root / 'private.txt').write_text('test-only-secret')
        self.q = self.home / '.config/containers/systemd/fast-note-sync.container'
        self.q.parent.mkdir(parents=True)
        self.q.write_text(f'ContainerName=fast-note-sync\nImage={IMAGE}\nVolume={self.root}/config:/fast-note-sync/config\nVolume={self.root}/storage:/fast-note-sync/storage\n')
        self.registry = self.home / '.config/fast-note-sync/deployment.json'
        self.registry.parent.mkdir()
        self.registry.write_text(json.dumps({'data-directory': str(self.root)}))
        env = patch.dict(os.environ, HOME=str(self.home), XDG_CONFIG_HOME=str(self.home / '.config'), FNS_HOME='')
        env.start()
        self.addCleanup(env.stop)
        self.container = True
        self.loaded = True
        self.image = True
        self.shared = False
        self.foreign = False
        self.fail_stop = False
        self.calls = []

    def tool(self, *args):
        self.calls.append(args)
        code, output = 0, ''
        if args[:3] == ('podman', 'container', 'exists'):
            code = 0 if self.container else 1
        elif args[:3] == ('podman', 'image', 'exists'):
            code = 0 if self.image else 1
        elif args[:2] == ('podman', 'inspect'):
            output = json.dumps([{'Image': IMAGE, 'Mounts': [
                {'Destination': '/fast-note-sync/config', 'Source': str(self.root / ('other' if self.foreign else 'config'))},
                {'Destination': '/fast-note-sync/storage', 'Source': str(self.root / 'storage')}]}])
        elif args[:3] == ('systemctl', '--user', 'show'):
            output = f'LoadState={"loaded" if self.loaded else "not-found"}\nSourcePath={self.q if self.loaded else ""}\n'
            code = 0 if self.loaded else 1
        elif args[:3] == ('systemctl', '--user', 'stop'):
            code = 1 if self.fail_stop else 0
        elif args[:3] == ('systemctl', '--user', 'daemon-reload'):
            self.loaded = self.q.exists()
        elif args[:2] == ('podman', 'rm'):
            self.container = False
        elif args[:2] == ('podman', 'rmi'):
            self.image = False
        elif args[:2] == ('podman', 'ps'):
            output = 'other-container\n' if self.shared else ''
        return subprocess.CompletedProcess(args, code, output, 'test-only-secret')

    def execute(self, answers):
        output = io.StringIO()
        with patch('uninstall.run', side_effect=self.tool), patch('builtins.input', side_effect=answers), contextlib.redirect_stdout(output):
            status = uninstall.uninstall()
        self.assertNotIn('test-only-secret', output.getvalue())
        for retained in ('PostgreSQL', 'Cloudflare', 'Linux account', 'Other image'):
            self.assertIn(retained, output.getvalue())
        return status, output.getvalue()

    def test_default_keeps_data_image_and_selection_and_can_repeat(self):
        self.assertEqual(self.execute(['', '', 'UNINSTALL'])[0], 0)
        self.assertFalse(self.q.exists())
        self.assertFalse(self.container)
        self.assertTrue(self.image)
        self.assertTrue(self.registry.exists())
        self.assertTrue((self.root / 'private.txt').exists())
        self.assertEqual(self.execute(['', '', 'UNINSTALL'])[0], 0)

    def test_explicit_delete_and_repeat_when_everything_absent(self):
        self.assertEqual(self.execute(['y', str(self.root), 'y', 'UNINSTALL'])[0], 0)
        self.assertFalse(self.root.exists())
        self.assertFalse(self.registry.exists())
        self.assertFalse(self.image)
        self.assertEqual(self.execute([str(self.root), '', '', 'UNINSTALL'])[0], 0)
        self.assertFalse(self.root.exists())

    def test_cancel_does_not_remove(self):
        self.assertEqual(self.execute(['', '', 'no'])[0], 0)
        self.assertTrue(self.q.exists())
        self.assertTrue(self.container)

    def test_wrong_directory_confirmation_does_not_stop_service(self):
        self.assertEqual(self.execute(['y', '/wrong'])[0], 1)
        self.assertNotIn(('systemctl', '--user', 'stop', 'fast-note-sync.service'), self.calls)

    def test_foreign_container_is_untouched(self):
        self.foreign = True
        self.assertEqual(self.execute([])[0], 1)
        self.assertTrue(self.q.exists())
        self.assertTrue(self.container)

    def test_foreign_quadlet_is_untouched(self):
        self.q.write_text('ContainerName=somebody-else\n')
        self.assertEqual(self.execute([])[0], 1)
        self.assertTrue(self.q.exists())

    def test_stop_failure_preserves_data_and_reports_incomplete(self):
        self.fail_stop = True
        status, output = self.execute(['y', str(self.root), 'y', 'UNINSTALL'])
        self.assertEqual(status, 1)
        self.assertTrue(self.q.exists())
        self.assertTrue(self.root.exists())
        self.assertIn('incomplete or unverified', output)

    def test_shared_image_is_kept(self):
        self.shared = True
        status, output = self.execute(['', 'y', 'UNINSTALL'])
        self.assertEqual(status, 0)
        self.assertTrue(self.image)
        self.assertIn('used by another container', output)

    def test_busy_deployment_is_not_touched(self):
        with (self.root / 'deploy.lock').open('a') as lock:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
            self.assertEqual(self.execute([])[0], 1)
        self.assertEqual(self.calls, [])
        self.assertTrue(self.q.exists())

    def test_nested_mount_prevents_data_deletion(self):
        with patch('uninstall.os.path.ismount', return_value=True):
            self.assertEqual(self.execute(['y'])[0], 1)
        self.assertTrue(self.q.exists())
        self.assertTrue(self.root.exists())

    def test_partial_data_removal_preserves_identity_for_retry(self):
        with patch('uninstall.shutil.rmtree', side_effect=PermissionError):
            (self.root / 'storage').mkdir()
            self.assertEqual(self.execute(['y', str(self.root), '', 'UNINSTALL'])[0], 1)
        self.assertTrue((self.root / 'deployment.json').exists())
        self.assertEqual(self.execute(['y', str(self.root), '', 'UNINSTALL'])[0], 0)
        self.assertFalse(self.root.exists())


if __name__ == '__main__':
    unittest.main()
