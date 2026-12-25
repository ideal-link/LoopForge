from pathlib import Path
from tempfile import TemporaryDirectory
import unittest
from unittest.mock import patch

import checkpoint_retention as gc
original_remote = gc.remote_files


class TestRetention(unittest.TestCase):
    def setUp(self):
        tmp = TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        base = Path(tmp.name)
        self.root = base/'checkpoints'
        self.root.mkdir()
        self.state = dict(database='test', owners={}, unused={})
        self.db = dict(database='test', live={}, runs=set(), busy=set())
        self.key = 'ext1-'+'a'*48
        self.other = 'ext1-'+'b'*48
        self.file = self.root/(self.key+'.age')
        self.file.write_bytes(b'ciphertext')
        self.cloud = {self.key: {'Size':10,'ID':'first'}}
        self.trash = []
        def fake_transfer(args, **kwargs):
            self.assertIn('--drive-use-trash=true',args)
            self.assertIn('deletefile',args)
            name = args[-1].split('/')[-1].removesuffix('.age')
            del self.cloud[name]
            self.trash.append(name)
        for item in (patch.multiple(gc, ROOT=self.root, STATE=base, PINS=base/'pins',
                     remote_files=lambda: self.cloud.copy(), manifest=lambda: self.db),
                     patch.object(gc.subprocess, 'run', fake_transfer)):
            item.start()
            self.addCleanup(item.stop)

    def test_deleted(self):
        self.db['live'][self.key]='owner'
        self.db['runs'].add('owner')
        gc.reconcile(self.state,apply=True)
        self.assertTrue(self.file.exists())
        del self.db['live'][self.key]
        self.db['runs'].clear()
        gc.reconcile(self.state)
        self.assertTrue(self.file.exists())
        gc.reconcile(self.state,apply=True)
        self.assertFalse(self.file.exists())
        self.assertEqual(self.trash,[self.key])
        gc.reconcile(self.state,apply=True)
        self.assertFalse(self.state['owners'])

    def test_replaced(self):
        self.state['owners'][self.key]='owner'
        self.db['runs'].add('owner')
        self.db['live'][self.other]='owner'
        self.cloud[self.other]={'Size':11,'ID':'second'}
        gc.reconcile(self.state,apply=True)
        self.assertTrue(self.file.exists())
        self.assertEqual(self.trash,[self.key])
        self.assertIn(self.other,self.cloud)
        self.state['unused'][self.key]=0
        self.db['busy'].add('owner')
        gc.reconcile(self.state,apply=True)
        self.assertTrue(self.file.exists())
        self.db['busy'].clear()
        gc.reconcile(self.state,apply=True)
        self.assertFalse(self.file.exists())

    def test_unpublished_pin_and_reference_recheck(self):
        sentinel=self.root/'unrelated.age'
        sentinel.write_bytes(b'other')
        link=self.root/(self.other+'.age')
        link.symlink_to(sentinel)
        gc.reconcile(self.state,apply=True)
        self.assertTrue(self.file.exists())
        self.state['unused'][self.key]=0
        gc.PINS.write_text(self.key)
        gc.reconcile(self.state,apply=True)
        gc.PINS.unlink()
        newer=dict(self.db,live={self.key:'owner'})
        with patch.object(gc,'manifest',side_effect=[self.db,newer,newer]):
            gc.reconcile(self.state,apply=True)
        self.assertTrue(self.file.exists())
        self.assertFalse(self.trash)
        gc.reconcile(self.state,apply=True)
        self.assertTrue(link.is_symlink())
        self.assertTrue(sentinel.exists())
        self.assertFalse(self.file.exists())

    def test_changed_database(self):
        self.db['database']='other'
        with self.assertRaises(ValueError):
            gc.reconcile(self.state,apply=True)
        self.assertTrue(self.file.exists())
        self.assertFalse(self.trash)

    def test_duplicate_remote(self):
        files=[dict(Path=self.key+'.age',ID=str(i)) for i in (1,2)]
        with patch.object(gc.subprocess,'check_output',return_value=gc.json.dumps(files)):
            with self.assertRaises(ValueError):
                original_remote()


if __name__ == '__main__':
    unittest.main()
