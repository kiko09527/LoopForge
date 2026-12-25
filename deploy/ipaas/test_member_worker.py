import base64
import io
import tarfile
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

import member_worker as worker


class MemberWorker(unittest.TestCase):
    def setUp(self):
        self.data = dict(minutes=1, sha="a"*40, check=False)
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.directory = Path(temp.name)

    def archive(self, extra=None):
        source = io.BytesIO()
        with tarfile.open(fileobj=source, mode="w", format=tarfile.PAX_FORMAT,
                          pax_headers={"comment": self.data["sha"]}) as tar:
            for name in ["app/main.py", "requirements.txt"]:
                tar.addfile(tarfile.TarInfo(name))
            if extra:
                tar.addfile(extra)
        self.data["source"] = base64.b64encode(source.getvalue())

    def test_source(self):
        self.archive()
        worker.unpack(self.data, self.directory)
        self.assertTrue((self.directory / "app/main.py").exists())
        self.assertEqual((self.directory / "app").stat().st_mode & 0o777, 0o755)
        self.assertEqual((self.directory / "app/main.py").stat().st_mode & 0o777, 0o644)
        self.data["sha"] = "b"*40
        with self.assertRaises(ValueError):
            worker.unpack(self.data, self.directory)

    def test_reject_link(self):
        link = tarfile.TarInfo("app/link")
        link.type = tarfile.SYMTYPE
        link.linkname = "/tmp"
        self.archive(link)
        with self.assertRaises(ValueError):
            worker.unpack(self.data, self.directory)

    @patch.object(worker, "current", return_value=["old", "healthy"])
    @patch.object(worker, "healthy", side_effect=[False, True])
    @patch.object(worker, "docker", side_effect=["old", "", "", "new", "", "", "", "", ""])
    def test_rollback(self, docker, healthy, current):
        ok, label = worker.release(self.data, self.directory)
        self.assertFalse(ok)
        self.assertIn("恢复旧版本", label)
        self.assertEqual(docker.call_args_list[-2].args, ("tag", "old", worker.IMAGE))
        self.assertEqual(docker.call_args_list[-1].args, worker.COMPOSE)

    @patch.object(worker, "current", return_value=["old", "healthy"])
    @patch.object(worker, "docker", side_effect=["old", "a"*40])
    def test_already_running(self, docker, current):
        self.assertTrue(worker.release(self.data, self.directory)[0])
        self.assertEqual(docker.call_count, 2)
