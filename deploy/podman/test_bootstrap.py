"""Isolated bootstrap contract tests; no database or container required."""
import contextlib
import io
import json
import os
from pathlib import Path
import runpy
import stat
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch

HELPER = Path(__file__).with_name('configure.py')

class BootstrapTest(unittest.TestCase):
    def execute(self, root, role_exists=False, owner='', fail_create=False):
        calls = []
        password_paths = []
        def sql(argv, **kw):
            self.assertNotIn('administrator-secret', repr(argv))
            p = Path(kw['env']['PGPASSFILE']); password_paths.append(p)
            self.assertEqual(stat.S_IMODE(p.stat().st_mode), 0o600)
            statement = kw['input']; calls.append(statement)
            result = ''
            if 'SELECT 1 FROM pg_roles' in statement:
                result = '1' if role_exists else ''
            elif 'SELECT rolsuper' in statement:
                result = 'f'
            elif 'SELECT pg_get_userbyid' in statement:
                result = owner
            return subprocess.CompletedProcess(argv, 1 if fail_create and statement.startswith('CREATE DATABASE') else 0, result, '')
        answers = ['admin', 'postgres'] if (root/'database.json').exists() else ['db.example', '', '', '', '', 'admin', 'postgres']
        with patch.object(sys, 'argv', [str(HELPER), 'database', str(root)]), patch('builtins.input', side_effect=answers), patch('getpass.getpass', return_value='administrator-secret'), patch('subprocess.run', side_effect=sql), contextlib.redirect_stdout(io.StringIO()):
            try:
                runpy.run_path(str(HELPER), run_name='__main__')
            finally:
                self.assertTrue(all(not p.exists() for p in password_paths))
        return calls

    def test_create_then_repeat_preserves_credentials(self):
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            calls = self.execute(root)
            self.assertTrue(any(s.startswith('CREATE DATABASE') for s in calls))
            saved = (root/'database.json').read_bytes()
            self.assertNotIn(b'administrator-secret', saved)
            calls = self.execute(root, True, 'fast_note_sync_app')
            self.assertFalse(any(s.startswith(('CREATE', 'ALTER', 'DROP')) for s in calls))
            self.assertEqual(saved, (root/'database.json').read_bytes())

    def test_conflicting_owner_refuses_takeover(self):
        with tempfile.TemporaryDirectory() as td:
            with self.assertRaisesRegex(RuntimeError, 'owner conflicts'):
                self.execute(Path(td), True, 'someone_else')

    def test_partial_failure_retains_credentials_for_retry(self):
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            with self.assertRaises(RuntimeError):
                self.execute(root, fail_create=True)
            saved = (root/'database.json').read_bytes()
            calls = self.execute(root, role_exists=True)
            self.assertFalse(any(s.startswith('CREATE ROLE') for s in calls))
            self.assertEqual(saved, (root/'database.json').read_bytes())

if __name__ == '__main__':
    unittest.main()
