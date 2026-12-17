"""Deployment directory selection; uses isolated directories only."""
import json
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import storage_home


class StorageHomeTest(unittest.TestCase):
    def setUp(self):
        td = tempfile.TemporaryDirectory()
        self.addCleanup(td.cleanup)
        self.root = Path(td.name).resolve()
        self.registry = self.root / 'settings/fast-note-sync/deployment.json'
        env = patch.dict(os.environ, {'HOME': str(self.root), 'XDG_CONFIG_HOME': str(self.root / 'settings'), 'FNS_HOME': ''})
        env.start()
        self.addCleanup(env.stop)

    def test_first_selection_and_reuse(self):
        target = self.root / 'chosen-data'
        with patch('builtins.input', return_value=str(target)) as prompt:
            self.assertEqual(storage_home.select(), target)
            self.assertEqual(storage_home.select(), target)
            prompt.assert_called_once()
        self.assertEqual(self.registry.stat().st_mode & 0o777, 0o600)
        self.assertEqual(json.loads(self.registry.read_text())['data-directory'], str(target))

    def test_explicit_override_does_not_replace_saved_selection(self):
        with patch('builtins.input', return_value=str(self.root / 'original')):
            storage_home.select()
        original = self.registry.read_bytes()
        with patch.dict(os.environ, FNS_HOME=str(self.root / 'override')), patch('builtins.input', side_effect=AssertionError):
            self.assertEqual(storage_home.select(), self.root / 'override')
        self.assertEqual(self.registry.read_bytes(), original)

    def test_invalid_paths_do_not_save(self):
        for value in ('', 'relative/data', '/', str(self.root / 'with space'), str(Path(storage_home.__file__).resolve().parent)):
            with self.subTest(value=value), patch('builtins.input', return_value=value), self.assertRaises(ValueError):
                storage_home.select()
            self.assertFalse(self.registry.exists())

    def test_cancellation_does_not_save(self):
        with patch('builtins.input', side_effect=EOFError), self.assertRaises(EOFError):
            storage_home.select()
        self.assertFalse(self.registry.exists())

    def test_missing_saved_directory_is_not_recreated(self):
        target = self.root / 'data'
        with patch('builtins.input', return_value=str(target)):
            storage_home.select()
        target.rmdir()
        with self.assertRaises(ValueError):
            storage_home.select()
        self.assertFalse(target.exists())

    def test_existing_data_preserved(self):
        target = self.root / 'existing'
        target.mkdir()
        existing = target / 'database.json'
        existing.write_text('existing private settings')
        with patch('builtins.input', return_value=str(target)):
            storage_home.select()
        self.assertEqual(existing.read_text(), 'existing private settings')


if __name__ == '__main__':
    unittest.main()
