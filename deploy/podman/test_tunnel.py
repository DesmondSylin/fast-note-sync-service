"""Private Tunnel configuration regression tests; no live services or credentials."""
import contextlib
import io
from pathlib import Path
import tempfile
import unittest
import warnings
from unittest.mock import patch

import yaml
import tunnel


class TunnelTest(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        (self.root / 'config').mkdir()
        self.path = self.root / 'config/config.yaml'
        self.data = {'server': {'http-port': ':9000', 'ext-api-url': ''},
                     'cloudflare': {'enabled': False, 'token': '', 'log-enabled': True},
                     'database': {'password': 'test-db-secret'}, 'security': {'auth-token-key': 'test-key'}}
        self.original = yaml.safe_dump(self.data).encode()
        self.path.write_bytes(self.original)

    def run_config(self, url='https://notes.example.com/', token='test-token'):
        output = io.StringIO()
        with patch('builtins.input', return_value=url), patch('getpass.getpass', return_value=token), contextlib.redirect_stdout(output):
            tunnel.configure(self.root)
        return output.getvalue()

    def test_save_backup_permissions_and_preserve_unrelated_settings(self):
        output = self.run_config()
        data = yaml.safe_load(self.path.read_bytes())
        self.assertEqual(data['server']['ext-api-url'], 'https://notes.example.com')
        self.assertEqual(data['cloudflare'], {'enabled': True, 'token': 'test-token', 'log-enabled': False})
        for key in ('database', 'security'):
            self.assertEqual(data[key], self.data[key])
        backups = list((self.root / 'backups').glob('*.yaml'))
        self.assertEqual(len(backups), 1)
        self.assertEqual(backups[0].read_bytes(), self.original)
        for path in (self.path, backups[0]):
            self.assertEqual(path.stat().st_mode & 0o777, 0o600)
        for secret in ('test-token', 'test-db-secret', 'notes.example.com'):
            self.assertNotIn(secret, output)

    def test_repeat_and_rotate(self):
        self.run_config()
        first = self.path.read_bytes()
        self.run_config()
        self.assertEqual(self.path.read_bytes(), first)
        self.assertEqual(len(list((self.root / 'backups').glob('*.yaml'))), 1)
        self.run_config('https://new.example.com', 'replacement-token')
        self.assertEqual(yaml.safe_load(self.path.read_bytes())['cloudflare']['token'], 'replacement-token')
        self.assertEqual(len(list((self.root / 'backups').glob('*.yaml'))), 2)

    def test_invalid_input_preserves_config(self):
        for url, token in [('http://notes.example.com', 'token'), ('https://user:secret@notes.example.com', 'token'),
                           ('https://notes.example.com/path', 'token'), ('https://notes.example.com', ''),
                           ('https://notes.example.com', 'command --token value')]:
            with self.subTest(url=url), self.assertRaises(ValueError):
                self.run_config(url, token)
            self.assertEqual(self.path.read_bytes(), self.original)
            self.assertFalse((self.root / 'backups').exists())

    def test_cancel_before_write(self):
        with patch('builtins.input', return_value='https://notes.example.com'), patch('getpass.getpass', side_effect=EOFError):
            with self.assertRaises(EOFError):
                tunnel.configure(self.root)
        self.assertEqual(self.path.read_bytes(), self.original)

    def test_refuses_echoing_password_fallback(self):
        def insecure_prompt(*args):
            warnings.warn('No terminal', tunnel.getpass.GetPassWarning)
            return 'test-token'
        with patch('builtins.input', return_value='https://notes.example.com'), patch('getpass.getpass', side_effect=insecure_prompt):
            with self.assertRaises(tunnel.getpass.GetPassWarning):
                tunnel.configure(self.root)
        self.assertEqual(self.path.read_bytes(), self.original)

    def test_refuses_configuration_inside_checkout(self):
        with self.assertRaises(ValueError):
            tunnel.configure(Path(tunnel.__file__).resolve().parent / 'private-data')

    def test_backup_failure_keeps_original_and_removes_temp(self):
        (self.root / 'backups').write_text('not a directory')
        with self.assertRaises(OSError):
            self.run_config()
        self.assertEqual(self.path.read_bytes(), self.original)
        self.assertEqual(list(self.path.parent.glob('.tunnel-*')), [])


if __name__ == '__main__':
    unittest.main()
