#!/usr/bin/env python3
"""Run as a host timer. Retain all volumes, runtime images and tagged releases."""
import fcntl
import json
import os
from pathlib import Path
import re
import shutil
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


# The compact host retains the running release and its rollback image. Both
# pin their keys even if no CLI is currently running. Older images use Git IDs.
TOOL_KEY = re.compile(r'(?:tc-v1-[a-f0-9]{64}|[a-f0-9]{40})')


def image_key(labels):
    key = labels.get('io.loopforge.toolchain', labels.get('org.opencontainers.image.revision', ''))
    if not TOOL_KEY.fullmatch(key):
        raise ValueError('unknown toolchain key; skipping maintenance')
    return key


def pinned_toolchains(root):
    ids = docker('image', 'ls', '-aq', '--no-trunc', '--filter', 'label=io.loopforge.compact.release=1').split()
    if not ids:
        raise ValueError('no compact images')
    pins = {image_key(json.loads(line)) for line in docker(
        'image', 'inspect', '--format', '{{json .Config.Labels}}', *sorted(set(ids))).splitlines()}
    containers = docker('ps', '-aq', '--no-trunc').split()
    if not containers:
        raise ValueError('no platform container')
    fmt = '{{json .Mounts}}\t{{json .Config.Labels}}\t{{.State.Running}}'
    active = False
    for row in docker('inspect', '--type=container', '--format', fmt, *containers).splitlines():
        mounts, labels, running = row.split('\t')
        labels = json.loads(labels) or {}
        for mount in json.loads(mounts) or []:
            path = Path(mount.get('Source', ''))
            if path == DATA and mount.get('RW'):
                if labels.get('io.loopforge.compact.release') != '1':
                    raise ValueError('unrecognized platform sharing data')
                pins.add(image_key(labels))
                active |= running == 'true'
            if root in path.parents:
                pins.add(path.relative_to(root).parts[0])
    if not active:
        raise ValueError('platform offline')
    return pins


def process_pins(root):
    # Sandboxes bind the whole CLI parent. docker exec passes the selected
    # subdirectory to individual processes, not the container configuration.
    pattern = re.compile(re.escape(os.fsencode(root) + b'/') + rb'(' + TOOL_KEY.pattern.encode() + rb')')
    pins = set()

    def scan(data):
        pins.update(os.fsdecode(key) for key in pattern.findall(data))

    scan(Path('/proc/self/mountinfo').read_bytes())
    for proc in Path('/proc').glob('[0-9]*'):
        try:
            for item in ('cmdline', 'environ', 'maps'):
                scan((proc/item).read_bytes())
            for link in [proc/'cwd', proc/'exe', *(proc/'fd').iterdir()]:
                try:
                    scan(os.fsencode(os.readlink(link)))
                except FileNotFoundError:
                    pass
        except (FileNotFoundError, ProcessLookupError):
            continue
    return pins


def retired_toolchains(root, pinned, now):
    for directory in root.iterdir():
        key = directory.name
        if not TOOL_KEY.fullmatch(key):
            continue
        stamp = STATE/('unused-toolchain-' + key)
        marker = directory/'.ready'
        if (key in pinned or directory.is_symlink() or not directory.is_dir()
                or marker.is_symlink() or not marker.is_file()):
            stamp.unlink(missing_ok=True)
            continue
        if not stamp.exists():
            stamp.touch()
        elif now - max(stamp.stat().st_mtime, marker.stat().st_mtime) >= DAY:
            yield directory, stamp


def clean_toolchains():
    root = DATA/'cli'/'toolchain'
    if not root.is_dir() or root.resolve() != root or not shutil.rmtree.avoids_symlink_attacks:
        return
    with (root/'.lock').open('rb') as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        pins = pinned_toolchains(root)
        if any(TOOL_KEY.fullmatch(d.name) and d.name not in pins for d in root.iterdir()):
            pins.update(process_pins(root))
        for directory, stamp in retired_toolchains(root, pins, time.time()):
            shutil.rmtree(directory)
            stamp.unlink(missing_ok=True)
            print('Removed idle sandbox toolchain', directory.name)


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
    if os.getenv('LOOPFORGE_COMPACT_TOOLCHAINS') == '1':
        try:
            clean_toolchains()
        except (OSError, ValueError, subprocess.SubprocessError) as exc:
            print('Toolchain maintenance skipped:', type(exc).__name__, str(exc)[:120])
    clean_images(high)
    last=STATE/'builder'
    if not last.exists() or time.time()-last.stat().st_mtime >= (1800 if high else DAY) or (high and last.read_text()!='high'):
        age='24h' if high else '168h'
        print(docker('builder','prune','--force','--filter','until='+age))
        last.write_text('high' if high else 'normal')
    print(f'LoopForge disk {used}% -> {report()}%')


if __name__=='__main__':
    main()
