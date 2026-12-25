import fcntl
import os
from pathlib import Path
import runpy
import subprocess
import tempfile
import unittest
from unittest.mock import patch

from toolchain_digest import digest


class ToolchainStorageTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.data = Path(temp.name).resolve()
        self.root = self.data/'cli/toolchain'
        self.root.mkdir(parents=True)
        (self.root/'.lock').touch()
        with patch.dict(os.environ, LOOPFORGE_DATA_DIR=str(self.data), STATE_DIRECTORY=str(self.data)):
            self.m = runpy.run_path(str(Path(__file__).with_name('storage-maintenance.py')))

    def test_digest(self):
        prefix = self.data/'node'
        python = self.data/'python'
        python.mkdir()
        (prefix/'bin').mkdir(parents=True)
        node = prefix/'bin/node'
        pkg = prefix/'lib/node_modules/@org/cli'
        pkg.mkdir(parents=True)
        cli = pkg/'run'
        for part in (node, cli, python/'python3'):
            part.write_text('old')
        link = prefix/'bin/run'
        link.symlink_to('../lib/node_modules/@org/cli/run')
        start = digest(prefix, python)
        (prefix/'bin/agentflow').write_text('new app')
        os.utime(node, (10, 10))
        self.assertEqual(digest(prefix, python), start)
        for part in (node, cli, python/'python3'):
            part.write_text('new')
            self.assertNotEqual(digest(prefix, python), start)
            part.write_text('old')
        node.chmod(0o755)
        self.assertNotEqual(digest(prefix, python), start)
        node.chmod(0o644)
        link.unlink()
        link.symlink_to('../lib/node_modules/@org/cli/new')
        self.assertNotEqual(digest(prefix, python), start)

    def test_retention(self):
        protect = 'tc-v1-'+'a'*64
        old = 'b'*40
        for key in [old, protect, '.stage-x', 'unknown']:
            entry = self.root/key
            entry.mkdir()
            (entry/'.ready').touch()
            os.utime(entry/'.ready', (1, 1))
        (self.root/('d'*40)).symlink_to(self.root/old)
        (self.root/('e'*40)).mkdir()
        clean = self.m['clean_toolchains']
        pins = {protect}
        busy = set()
        with patch.dict(clean.__globals__, pinned_toolchains=lambda root: pins.copy(),
                        process_pins=lambda root: busy):
            clean()
            stamp = self.data/('unused-toolchain-'+old)
            self.assertTrue(stamp.exists())
            os.utime(stamp, (1, 1))
            busy.add(old)
            clean()
            self.assertFalse(stamp.exists())
            self.assertTrue((self.root/old).exists())
            busy.clear()
            clean()
            os.utime(stamp, (1, 1))
            with (self.root/'.lock').open() as lock:
                fcntl.flock(lock, fcntl.LOCK_EX)
                with self.assertRaises(BlockingIOError):
                    clean()
            clean()
        self.assertFalse((self.root/old).exists())
        self.assertTrue((self.root/protect).exists())
        self.assertTrue((self.root/('d'*40)).is_symlink())
        for name in ['.stage-x', 'unknown', 'e'*40]:
            self.assertTrue((self.root/name).exists())

    def test_image_keys(self):
        key = self.m['image_key']
        revision = 'a'*40
        labels = {'org.opencontainers.image.revision': revision}
        self.assertEqual(key(labels), revision)
        labels['io.loopforge.toolchain'] = 'tc-v1-'+'b'*64
        self.assertEqual(key(labels), labels['io.loopforge.toolchain'])
        with self.assertRaises(ValueError):
            key({'io.loopforge.toolchain': '../wrong'})

    def test_sandbox_process(self):
        key = 'c'*40
        proc = subprocess.Popen(['sleep', '20'], env=dict(os.environ, AGENTFLOW_TOOLCHAIN=str(self.root/key)))
        try:
            self.assertIn(key, self.m['process_pins'](self.root))
        finally:
            proc.terminate()
            proc.wait()


if __name__ == '__main__':
    unittest.main()
