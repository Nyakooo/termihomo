import hashlib
import json
from pathlib import Path
import runpy
import tempfile
import unittest
from unittest.mock import patch


class SnapshotTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name) / "geodata"
        self.root.mkdir()
        self.main = runpy.run_path(str(Path(__file__).resolve().parents[1] / "scripts/update-geodata.py"))["main"]
        names = self.main.__globals__["NAMES"]
        self.assets = [dict(name=name, browser_download_url=name, size=3,
                            digest="sha256:" + hashlib.sha256(b"new").hexdigest()) for name in names]
        self.readme = b"upstream"
        self.main.__globals__.update(ROOT=self.root, get=self.download)
        for name in ["README.md", "manifest.json", *(n + ".gz" for n in names.values())]:
            (self.root / name).write_bytes(b"old")

    def download(self, url):
        if url.endswith("/latest"):
            return json.dumps(dict(assets=self.assets))
        return self.readme if url.endswith("README.md") else b"new"

    def snapshot(self):
        return {p.name: p.read_bytes() for p in self.root.iterdir()}

    def test_invalid_readme(self):
        before = self.snapshot()
        self.readme = b"\xff"
        with self.assertRaises(UnicodeError):
            self.main()
        self.assertEqual(before, self.snapshot())

    def test_failed_switch(self):
        before = self.snapshot()
        rename = Path.rename

        def fail_publish(path, target):
            if target == self.root and path.name == self.root.name:
                raise OSError("publish failed")
            return rename(path, target)

        with patch.object(Path, "rename", fail_publish), self.assertRaisesRegex(OSError, "publish failed"):
            self.main()
        self.assertEqual(before, self.snapshot())

    def test_update(self):
        self.main()
        files = self.snapshot()
        self.assertEqual(files["README.md"], b"old")
        self.assertEqual(len(json.loads(files["manifest.json"])), 4)
        self.assertEqual(files["UPSTREAM.md"], b"upstream\n")

    def test_restore_before_network(self):
        before = self.snapshot()
        self.root.rename(self.root.with_name("geodata.previous"))
        def offline(url):
            raise OSError("offline")

        self.main.__globals__["get"] = offline
        with self.assertRaisesRegex(OSError, "offline"):
            self.main()
        self.assertEqual(self.snapshot(), before)

    def test_interrupted_cleanup(self):
        self.main()
        previous = self.root.with_name("geodata.previous")
        previous.mkdir()
        (previous / "manifest.json").write_text("old")
        self.main.__globals__["recover_snapshot"]()
        self.assertFalse(previous.exists())
        self.assertTrue((self.root / "manifest.json").is_file())

    def test_keep_previous_if_replacement_is_invalid(self):
        self.main()
        previous = self.root.with_name("geodata.previous")
        previous.mkdir()
        (previous / "manifest.json").write_text("old")
        (self.root / "GeoIP.dat.gz").write_bytes(b"invalid")
        with self.assertRaises(OSError):
            self.main.__globals__["recover_snapshot"]()
        self.assertEqual((previous / "manifest.json").read_text(), "old")
