#!/usr/bin/env python3
"""Private configuration and PostgreSQL bootstrap helpers (no credentials in argv)."""
import getpass
import json
import os
from pathlib import Path
import secrets
import shutil
import subprocess
import sys
import tempfile
import yaml

os.umask(0o077)

def save(path, data):
    temp = path.with_suffix('.tmp')
    temp.write_text(json.dumps(data))
    temp.chmod(0o600)
    temp.replace(path)

def sql_ident(value):
    return '"' + value.replace('"', '""') + '"'

def sql_literal(value):
    return "'" + value.replace("'", "''") + "'"

def query(c, user, password, database, sql):
    # libpq password file exists only for this invocation, with mode 0600.
    with tempfile.TemporaryDirectory() as td:
        pgpass = Path(td) / 'pgpass'
        pgpass.write_text('*:*:*:*:' + password.replace('\\', '\\\\').replace(':', '\\:') + '\n')
        pgpass.chmod(0o600)
        env = dict(os.environ, PGHOST=c['host'], PGPORT=str(c['port']), PGUSER=user,
                   PGDATABASE=database, PGSSLMODE=c['ssl-mode'], PGPASSFILE=str(pgpass), PGCONNECT_TIMEOUT='10')
        p = subprocess.run(['psql', '-X', '-w', '-A', '-t', '-v', 'ON_ERROR_STOP=1'],
                           input=sql, text=True, capture_output=True, env=env)
        if p.returncode:
            raise RuntimeError('PostgreSQL operation failed; check connectivity, TLS, credentials and permissions. SQL output suppressed to protect secrets.')
        return p.stdout.strip()

mode = sys.argv[1]
if mode == 'context':
    src, dst = map(Path, sys.argv[2:4])
    files = subprocess.check_output(['git', '-C', str(src), 'ls-files', '-z'], text=True).split('\0')
    # Only tracked application inputs; dedicated build definition is supplied separately.
    for name in filter(None, files):
        if name.startswith(('storage/', 'build/', '.git/', '.github/', 'deploy/')):
            continue
        p = src / name
        if p.is_file() and not p.is_symlink():
            target = dst / name
            target.parent.mkdir(parents=True, exist_ok=True)
            shutil.copyfile(p, target)
elif mode == 'database':
    root = Path(sys.argv[2]); path = root / 'database.json'
    previous = json.loads(path.read_text()) if path.exists() else {}
    def prompt(label, key, default=''):
        value = previous.get(key, default)
        return input(f'{label} [{value}]: ' if value else f'{label}: ').strip() or str(value)
    c = {'host': prompt('PostgreSQL host', 'host'),
         'port': int(prompt('Port', 'port', 5432)),
         'ssl-mode': prompt('SSL mode', 'ssl-mode', 'require'),
         'name': prompt('Database', 'name', 'fast_note_sync'),
         'username': prompt('Service role', 'username', 'fast_note_sync_app')}
    if not c['host'] or not 1 <= c['port'] <= 65535:
        raise ValueError('A host and a port between 1 and 65535 are required.')
    if c['ssl-mode'] not in ('disable', 'allow', 'prefer', 'require', 'verify-ca', 'verify-full'):
        raise ValueError('Invalid SSL mode; use disable, allow, prefer, require, verify-ca or verify-full.')
    same_role = all(c[k] == previous.get(k) for k in ('host', 'port', 'username'))
    c['password'] = previous['password'] if same_role else secrets.token_hex(32)
    admin = input('Administrator role: ').strip()
    password = getpass.getpass('Administrator password: ')
    maintenance = input('Maintenance database [postgres]: ').strip() or 'postgres'
    if c != previous:
        if previous:
            with tempfile.NamedTemporaryFile(mode='w', prefix='database.previous-', suffix='.json', dir=root, delete=False) as backup:
                json.dump(previous, backup)
        save(path, c)  # Keep credentials for retries, even if database creation fails.
    run = lambda sql: query(c, admin, password, maintenance, sql)
    role, db = sql_ident(c['username']), sql_ident(c['name'])
    if not run('SELECT 1 FROM pg_roles WHERE rolname=' + sql_literal(c['username']) + ';'):
        run(f'CREATE ROLE {role} LOGIN PASSWORD {sql_literal(c["password"])} NOSUPERUSER NOCREATEDB NOCREATEROLE;')
    if run('SELECT rolsuper OR rolcreatedb OR rolcreaterole FROM pg_roles WHERE rolname=' + sql_literal(c['username']) + ';') != 'f':
        raise RuntimeError('Existing role has unexpected privileges; refusing to modify it.')
    owner = run('SELECT pg_get_userbyid(datdba) FROM pg_database WHERE datname=' + sql_literal(c['name']) + ';')
    if owner and owner != c['username']:
        raise RuntimeError('Database owner conflicts; refusing takeover.')
    if not owner:
        run(f'CREATE DATABASE {db} OWNER {role};')
    query(c, c['username'], c['password'], c['name'], 'SELECT 1;')
    print('Database ready. Service credentials retained privately; administrator credentials discarded.')
elif mode == 'config':
    root = Path(sys.argv[2]); template = Path(sys.argv[3])
    config = root / 'config/config.yaml'
    bootstrap = json.loads((root / 'database.json').read_text())
    c = bootstrap
    if not config.exists():
        data = yaml.safe_load(template.read_text())
        for key in ('database', 'user-database'):
            data[key].update(c, type='postgres', schema='public')
            if os.environ.get('FNS_DB_CONTAINER_HOST'):
                data[key]['host'] = os.environ['FNS_DB_CONTAINER_HOST']
        data['server'].update({'http-port': ':9000', 'webgui-port': '', 'share-port': '', 'ext-api-url': input('External HTTPS URL: ').strip()})
        data['security']['auth-token-key'] = secrets.token_hex(32)
        data['security']['share-token-key'] = secrets.token_hex(32)
        config.write_text(yaml.safe_dump(data, allow_unicode=True, sort_keys=False))
        config.chmod(0o600)
    data = yaml.safe_load(config.read_text())
    for key in ('database', 'user-database'):
        c = data[key]
        if c['type'] != 'postgres':
            raise RuntimeError('Both database configurations must explicitly use postgres.')
        # Podman's host alias exists only inside the container. Preflight runs
        # on the host, using the bootstrap address but the actual runtime credentials.
        check = dict(c)
        if c['host'] == 'host.containers.internal':
            check['host'] = bootstrap['host']
        query(check, c['username'], c['password'], c['name'], 'SELECT 1;')
