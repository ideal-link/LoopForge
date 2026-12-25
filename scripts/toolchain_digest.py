"""Image build input for internal/runtime/toolchain.go. No application files."""
import hashlib
import os
from pathlib import Path
import stat


def digest(prefix=Path('/usr/local'), python=Path('/app/python')):
    # Version the copy layout separately from both the app and tool versions.
    h = hashlib.sha256(b'loopforge-sandbox-toolchain-v1\0')

    def add(path, name):
        info = path.lstat()
        h.update(os.fsencode(name) + b'\0' + str(info.st_mode).encode() + b'\0')
        if stat.S_ISLNK(info.st_mode):
            h.update(os.fsencode(os.readlink(path)) + b'\0')
        elif stat.S_ISDIR(info.st_mode):
            for child in sorted(path.iterdir()):
                add(child, name + '/' + child.name)
        elif stat.S_ISREG(info.st_mode):
            h.update(info.st_size.to_bytes(8, 'big'))
            with path.open('rb') as stream:
                for chunk in iter(lambda: stream.read(1024 * 1024), b''):
                    h.update(chunk)
        else:
            raise ValueError(f'unexpected toolchain entry: {name}')

    # Include packages even if a sandbox has not yet requested the lazy CLI.
    for entry in sorted((prefix / 'bin').iterdir()):
        if entry.name in ('node', 'npm', 'npx') or (
                entry.is_symlink() and os.readlink(entry).startswith('../lib/node_modules/')):
            add(entry, 'bin/' + entry.name)
    add(prefix / 'lib/node_modules', 'lib/node_modules')
    if python.is_dir():
        add(python, 'python')
    return h.hexdigest()


if __name__ == '__main__':
    print(digest())
