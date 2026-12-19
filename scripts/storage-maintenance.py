#!/usr/bin/env python3
"""Run as a host timer. Retain all volumes, runtime images and tagged releases."""
import fcntl
import json
import os
from pathlib import Path
import re
import subprocess
import syslog
import tempfile
import time

DATA = Path(os.environ['LOOPFORGE_DATA_DIR'])
STATE = Path(os.environ.get('STATE_DIRECTORY','/var/lib/loopforge-storage'))
STATUS = DATA/'loop-outputs'/'.disk-status.json'
CACHE = re.compile(r'agentflow-cache-([0-9a-f]{16}|runner)-([0-9a-f]{16}):latest')
DAY = 86400


def docker(*args):
    return subprocess.check_output(['docker', *args], text=True, timeout=120).strip()


def report():
    stat = os.statvfs(DATA)
    used = stat.f_blocks - stat.f_bfree
    total = used + stat.f_bavail
    percent = (used * 100 + total - 1) // total
    status = dict(used=percent, free=stat.f_bavail * stat.f_frsize, at=int(time.time()))
    with tempfile.NamedTemporaryFile(mode='w', dir=STATUS.parent, delete=False) as out:
        json.dump(status, out)
    os.chmod(out.name, 0o644)
    os.replace(out.name, STATUS)
    return percent


def clean_images(high):
    # Only touch sandbox cache tags for this installation. The lock is shared
    # with the Go builder, including the window before docker run.
    active = docker('ps', '-a', '--format', '{{.Names}}').splitlines()
    if any(n.startswith('agentflow-run-') for n in active):
        for stamp in STATE.glob('idle-*'):
            stamp.unlink()
        return
    images = {}
    for row in docker('image','ls','--no-trunc','--format','{{.ID}} {{.Repository}}:{{.Tag}}').splitlines():
        image, ref = row.split()
        if CACHE.fullmatch(ref):
            images.setdefault(image, []).append(ref)
    for image, tags in images.items():
        owned = [t for t in tags if not t.startswith('agentflow-cache-runner-')]
        if len(owned)!=1:
            continue
        name = owned[0].split(':')[0]
        alias = 'agentflow-cache-runner-'+name.split('-')[-1]+':latest'
        stamp = STATE / ('idle-'+image.split(':')[-1])
        lock = DATA/'workspaces'/'.locks'/'images'/(name+'.lock')
        try:
            with lock.open('rb') as f:
                fcntl.flock(f, fcntl.LOCK_EX|fcntl.LOCK_NB)
                if docker('ps','-aq','--filter','ancestor='+image):
                    stamp.unlink(missing_ok=True)
                    continue
                if not stamp.exists():
                    stamp.touch()
                    continue
                if time.time()-stamp.stat().st_mtime < (1 if high else 3)*DAY:
                    continue
                for tag in [alias,owned[0]]:
                    if tag in tags and docker('image','inspect','--format','{{.Id}}',tag)==image:
                        print(docker('image','rm',tag))
                stamp.unlink(missing_ok=True)
        except (FileNotFoundError,BlockingIOError):
            stamp.unlink(missing_ok=True)


def main():
    used=report()
    high=used>=85
    warning=STATE/'warning'
    if high and (not warning.exists() or time.time()-warning.stat().st_mtime>3600):
        syslog.syslog(syslog.LOG_WARNING, f'LoopForge disk usage {used}%, automatic cache cleanup requested')
        warning.touch()
    if not high and warning.exists():
        syslog.syslog(syslog.LOG_NOTICE, f'LoopForge disk usage back to {used}%')
        warning.unlink()
    clean_images(high)
    last=STATE/'builder'
    if not last.exists() or time.time()-last.stat().st_mtime >= (1800 if high else DAY) or (high and last.read_text()!='high'):
        age='24h' if high else '168h'
        print(docker('builder','prune','--force','--filter','until='+age))
        last.write_text('high' if high else 'normal')
    print(f'LoopForge disk {used}% -> {report()}%')


if __name__=='__main__':
    main()
