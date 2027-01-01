import pathlib
import tempfile
import unittest
from unittest.mock import Mock, patch

import dev_wechat as worker


class LoginTests(unittest.TestCase):
    def test_only_explicit_boolean_is_accepted(self):
        with patch.object(worker.subprocess, "run") as run:
            for value, expected in [(b'true', True), (b'false', False), (b'"true"', None)]:
                run.return_value = Mock(returncode=0, stdout=b'{"login":' + value + b'}')
                self.assertIs(worker.login_state(), expected)
            run.return_value.returncode = 1
            self.assertIsNone(worker.login_state())

    def exercise(self, ready, confirmed, expected):
        with tempfile.TemporaryDirectory() as directory, \
                patch.object(worker, "start_service", return_value=ready), \
                patch.object(worker, "login_state", return_value=confirmed), \
                patch.object(worker, "emit") as emit, patch.object(worker, "cli") as cli, \
                patch.object(worker.time, "sleep"):
            root = pathlib.Path(directory)
            image = root / "login.jpg"
            image.write_bytes(b"\xff\xd8test\xff\xd9")
            self.assertIs(worker.login(root), expected)
            if not ready:
                cli.assert_not_called()
                emit.assert_not_called()
                return
            self.assertFalse(image.exists())
            events = [call.args[0] for call in emit.call_args_list]
            self.assertEqual(events, ["login"] if confirmed else ["login", "login_timeout"])

    def test_no_code_before_service(self):
        self.exercise(False, None, False)

    def test_unconfirmed_login_cannot_request_package(self):
        self.exercise(True, False, None)

    def test_confirmed_login(self):
        self.exercise(True, True, True)


class PreviewTests(unittest.TestCase):
    def test_only_safe_categories_leave_container(self):
        for message, kind in [("80051", "size"), ("无权限", "permission"), ("编译失败", "compile"),
                              ("invalid appid", "project"), ("ECONNRESET", "network"), ("unknown", "error")]:
            self.assertEqual(worker.classify_error((message + " private").encode()), "preview_" + kind)

    def test_result_and_timeout(self):
        with tempfile.TemporaryDirectory() as directory, patch.object(worker, "emit") as emit, \
                patch.object(worker.subprocess, "run") as run:
            root = pathlib.Path(directory)
            qr = root / "test.jpg"
            run.return_value = Mock(returncode=1, stdout=b"too large")
            worker.preview(root, qr)
            emit.assert_called_with("preview_size")
            run.return_value.returncode = 0
            qr.write_bytes(b"test")
            worker.preview(root, qr)
            emit.assert_called_with("preview", qr)
            self.assertFalse(qr.exists())
            run.side_effect = worker.subprocess.TimeoutExpired("preview", 240)
            worker.preview(root, qr)
            emit.assert_called_with("preview_timeout")
