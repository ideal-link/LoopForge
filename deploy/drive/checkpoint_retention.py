#!/usr/bin/env python3
"""Reconcile the local encrypted store and its optional, bounded Drive mirror."""
import argparse
import fcntl
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import time

ROOT = Path('/var/lib/loopforge/checkpoints')
STATE = Path('/var/lib/loopforge-checkpoint-retention')
PINS = Path('/etc/loopforge-drive/checkpoint-pins')
KEY = re.compile(r'ext1-[a-f0-9]{48}')
GRACE = 86400
REMOTE = 'lfdrive:LoopForge/Checkpoints-v1'
RCLONE = ['/usr/bin/rclone', '--config', '/etc/loopforge-drive/rclone.conf',
          '--contimeout', '10s', '--timeout', '60s', '--retries', '2',
          '--low-level-retries', '3', '--drive-use-trash=true']
SQL = """
START TRANSACTION READ ONLY;
SELECT @@server_uuid, DATABASE(), COUNT(*) FROM run_workspace_checkpoints;
SELECT COUNT(*) FROM projects;
SELECT HEX(run_id), COALESCE(archive_id,''), IF(restore_status='restoring'
 OR (lease_until > UTC_TIMESTAMP(3) AND COALESCE(lease_token,'')<>''),1,0)
 FROM run_workspace_checkpoints;
COMMIT;
"""


def manifest():
    # An interrupted export or a different database must never look empty.
    result = subprocess.check_output(
        ['docker', 'exec', '-i', os.environ['CHECKPOINT_MYSQL'], 'sh', '-ec',
         'MYSQL_PWD="$MYSQL_ROOT_PASSWORD" mysql -uroot "$MYSQL_DATABASE" -NBr'],
        text=True, input=SQL, timeout=30)
    header, projects, *rows = result.splitlines()
    uuid, name, count = header.split('\t')
    if not uuid or not name or int(projects) < 1 or len(rows) != int(count):
        raise ValueError('incomplete checkpoint inventory')
    owners, busy, runs = {}, set(), set()
    for row in rows:
        run, key, active = row.split('\t')
        if not run or run in runs or active not in ('0','1'):
            raise ValueError('invalid checkpoint row')
        runs.add(run)
        if active == '1':
            busy.add(run)
        if key.startswith('ext1-'):
            if not KEY.fullmatch(key) or key in owners:
                raise ValueError('ambiguous checkpoint object')
            owners[key] = run
    return {'database': uuid + '/' + name, 'live': owners, 'busy': busy, 'runs': runs}


def pins():
    if not PINS.exists():
        return set()
    keep = {line.split('#')[0].strip() for line in PINS.read_text().splitlines()} - {''}
    if any(not KEY.fullmatch(x) for x in keep):
        raise ValueError('malformed backup pin')
    return keep


def remote_files():
    files = json.loads(subprocess.check_output(
        RCLONE + ['lsjson', '--files-only', '--hash', '--hash-type', 'MD5', REMOTE], timeout=150))
    found = {}
    for row in files:
        key = row['Path'].removesuffix('.age')
        if not KEY.fullmatch(key) or row['Path'] != key+'.age':
            continue
        if key in found or not row.get('ID') or row.get('IsDir'):
            raise ValueError('ambiguous remote object')
        found[key] = row
    return found


def local_files():
    return {p.stem: p for p in ROOT.iterdir() if p.suffix == '.age' and
            KEY.fullmatch(p.stem) and not p.is_symlink() and p.is_file()}


def eligible(key, state, db, now):
    if not KEY.fullmatch(key) or key in db['live'] or key in pins():
        return False
    owner = state['owners'].get(key)
    if owner in db['busy']:
        return False
    # A previously recorded owner lost its checkpoint row entirely (run
    # deletion or chat retirement). Ordinary replacements and interrupted
    # uploads have a full grace period starting at first observed absence.
    return bool(owner and owner not in db['runs']) or now-state['unused'].get(key, now) >= GRACE


def save(state):
    stage = STATE/'index.tmp'
    with stage.open('w') as out:
        json.dump(state, out, sort_keys=True)
        out.flush()
        os.fsync(out.fileno())
    stage.replace(STATE/'index.json')


def checked(state):
    db = manifest()
    if db['database'] != state['database']:
        raise ValueError('database identity changed')
    return db


def cloud_expired(key, state, db, now, remote):
    if eligible(key, state, db, now):
        return True
    # Once a replacement is mirrored, keep just that version in Drive.
    owner = state['owners'].get(key)
    return (owner is not None and owner not in db['busy'] and key not in db['live']
            and key not in pins() and any(k in remote and run == owner
                                         for k, run in db['live'].items()))


def mirror(key, path):
    # Only ciphertext is uploaded. A failed copy never replaces a known file.
    subprocess.run(RCLONE + ['copyto', '--immutable', '--checksum', '--drive-chunk-size', '16M',
                             str(path), REMOTE+'/'+key+'.age'], check=True, timeout=1800)
    entry = remote_files().get(key)
    with path.open('rb') as stream:
        digest = hashlib.file_digest(stream, 'md5').hexdigest()
    if not entry or entry['Size'] != path.stat().st_size or entry['Hashes'].get('md5') != digest:
        raise ValueError('checkpoint mirror verification failed')
    return entry


def reconcile(state, apply=False, index_only=False):
    now = time.time()
    db = checked(state)
    local = local_files()
    state['owners'].update(db['live'])
    for key in db['live']:
        state['unused'].pop(key, None)
    if index_only:
        save(state)
        return
    # Local collection works even during a Drive outage. Freshly staged
    # objects have random new IDs and can never be mistaken for old versions.
    for key, path in local.items():
        if key not in db['live']:
            state['unused'].setdefault(key, now)
    if apply:
        save(state)
    for key, path in list(local.items()):
        if eligible(key, state, db, now) and eligible(key, state, checked(state), now):
            print('local remove' if apply else 'local candidate', key[:14], path.stat().st_size, flush=True)
            if apply and not path.is_symlink():
                path.unlink()
                del local[key]
    remote = remote_files()
    for key in remote.keys()-db['live'].keys():
        state['unused'].setdefault(key, now)
    if apply:
        save(state)
    copy_errors = []
    for key, run in db['live'].items():
        if key in remote or run in db['busy'] or key not in local:
            continue
        if checked(state)['live'].get(key) != run:
            continue
        print('drive mirror' if apply else 'mirror candidate', key[:14], flush=True)
        if apply:
            try:
                remote[key] = mirror(key, local[key])
            except (OSError, ValueError, subprocess.SubprocessError) as err:
                copy_errors.append(key[:14])
                print('mirror failed', key[:14], type(err).__name__, flush=True)
    # Delete only exact immutable names in the dedicated directory. The
    # Archive-* trees, application backups and unrelated files are out of scope.
    for key, row in list(remote.items()):
        if not cloud_expired(key, state, db, now, remote):
            continue
        latest = remote_files().get(key)
        if not latest or latest['ID'] != row['ID'] or not cloud_expired(key, state, checked(state), now, remote):
            continue
        print('drive trash' if apply else 'drive candidate', key[:14], row['Size'], flush=True)
        if apply:
            subprocess.run(RCLONE + ['deletefile', REMOTE+'/'+key+'.age'], check=True, timeout=150)
            if key in remote_files():
                raise ValueError('object still visible after trash request')
            del remote[key]
    if apply:
        existing = set(local) | set(remote) | set(db['live'])
        for field in ('unused', 'owners'):
            state[field] = {k: v for k, v in state[field].items() if k in existing}
        save(state)
    print('active', len(db['live']), 'local', len(local), 'drive', len(remote))
    if copy_errors:
        raise RuntimeError('mirror retry needed: ' + ', '.join(copy_errors))


if __name__ == '__main__':
    parser = argparse.ArgumentParser()
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument('--apply', action='store_true')
    mode.add_argument('--index-only', action='store_true')
    args = parser.parse_args()
    os.umask(0o077)
    STATE.mkdir(mode=0o700, exist_ok=True)
    with (STATE/'lock').open('a') as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        index = STATE/'index.json'
        if index.exists():
            state = json.loads(index.read_text())
        else:
            state = {'database': manifest()['database'], 'owners': {}, 'unused': {}}
        reconcile(state, args.apply, args.index_only)
