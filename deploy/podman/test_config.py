"""Host/container PostgreSQL address regression tests; no live services."""
import json
import os
from pathlib import Path
import runpy
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch
import yaml

HELPER = Path(__file__).with_name('configure.py')

class ConfigTest(unittest.TestCase):
    def check(self, container_host):
        with tempfile.TemporaryDirectory() as td:
            root = Path(td); (root/'config').mkdir()
            bootstrap = dict(host='192.0.2.10', port=5432, username='app', password='bootstrap-password', name='notes', **{'ssl-mode':'disable'})
            (root/'database.json').write_text(json.dumps(bootstrap))
            runtime = dict(bootstrap, type='postgres', host=container_host, password='runtime-password')
            config = root/'config/config.yaml'
            config.write_text(yaml.safe_dump({'database':runtime, 'user-database':dict(runtime, name='user_notes')}))
            original = config.read_bytes(); environments = []
            def sql(argv, **kw):
                env = kw['env']; environments.append(env)
                self.assertIn('runtime-password', Path(env['PGPASSFILE']).read_text())
                self.assertEqual(kw['input'], 'SELECT 1;')
                return subprocess.CompletedProcess(argv, 0, '1', '')
            with patch.object(sys, 'argv', [str(HELPER), 'config', str(root), '/unused/template']), patch('subprocess.run', side_effect=sql):
                runpy.run_path(str(HELPER), run_name='__main__')
            self.assertEqual(config.read_bytes(), original)
            self.assertEqual([e['PGDATABASE'] for e in environments], ['notes','user_notes'])
            return [e['PGHOST'] for e in environments]

    def test_container_host_alias_uses_bootstrap_address_for_host_check(self):
        self.assertEqual(self.check('host.containers.internal'), ['192.0.2.10']*2)

    def test_external_database_keeps_its_runtime_address(self):
        self.assertEqual(self.check('db.example'), ['db.example']*2)

    def test_first_config_supports_container_host_override(self):
        with tempfile.TemporaryDirectory() as td:
            root=Path(td); (root/'config').mkdir()
            c=dict(host='192.0.2.10', port=5432, username='app', password='test-only', name='notes', **{'ssl-mode':'disable'})
            (root/'database.json').write_text(json.dumps(c))
            template=root/'template.yaml'
            template.write_text(yaml.safe_dump(dict(database={}, **{'user-database':{},'server':{},'security':{}})))
            def sql(argv, **kw):
                self.assertEqual(kw['env']['PGHOST'],'192.0.2.10')
                return subprocess.CompletedProcess(argv,0,'1','')
            with patch.object(sys,'argv',[str(HELPER),'config',str(root),str(template)]), patch.dict(os.environ, FNS_DB_CONTAINER_HOST='host.containers.internal'), patch('builtins.input',return_value='https://notes.example'), patch('subprocess.run',side_effect=sql):
                runpy.run_path(str(HELPER),run_name='__main__')
            data=yaml.safe_load((root/'config/config.yaml').read_text())
            for key in ('database','user-database'):
                self.assertEqual(data[key]['host'],'host.containers.internal')

if __name__ == '__main__':
    unittest.main()
