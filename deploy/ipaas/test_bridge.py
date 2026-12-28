import threading
import unittest
from unittest.mock import patch

import bridge


class Client:
    BASE = "https://example.test"
    number = staticmethod(int)

    def __init__(self):
        self.posts = []
        self.results = {1: 4, 2: 3}
        self.barrier = threading.Barrier(2, timeout=3)

    def configure(self):
        pass

    def plan(self, pairs):
        return [{"name": pair.split("=")[0], "deploybranch": pair.split("=")[1],
                 "appid": i, "envid": 0, "canary": 0} for i, pair in enumerate(pairs, 1)]

    def request(self, path, body):
        self.posts.append(body["name"])
        if self.barrier:
            self.barrier.wait()
        return body["appid"]

    def detail(self, pid, timeout):
        return self.results[pid]


class Deployment(unittest.TestCase):
    def setUp(self):
        self.client = Client()
        self.journal = bridge.Journal(":memory:")
        self.addCleanup(self.journal.db.close)
        self.catalog = [{"name": n, "url": "https://example.test/" + n + ".git"} for n in ["a", "b"]]
        self.req = dict(Actor=1, Project="p", Issue="i", Run="r", Node="n", Attempt=1,
                        Targets=[dict(URL=t["url"], Branch="feature/A", SHA="a"*40) for t in self.catalog])

    def test_catalog_suffix(self):
        self.req["Targets"][0]["URL"] = "https://example.test/a/"
        self.assertIn("a", bridge.targets(self.req, self.catalog))
        self.req["Targets"][0]["URL"] = "https://example.test/other/a"
        with self.assertRaises(KeyError):
            bridge.targets(self.req, self.catalog)

    def batch(self):
        execute = bridge.execute
        def fast(*args, **kwargs):
            now = [0]
            return execute(*args, **kwargs, clock=lambda: now[0],
                           sleep=lambda seconds: now.__setitem__(0, now[0]+seconds))
        with patch.object(bridge, "execute", fast):
            return bridge.batch(self.req, self.catalog, self.client, self.journal, lambda msg: None)

    def add_member(self):
        url = "https://example.test/member-python.git"
        self.catalog.append(dict(name="member-python", url=url))
        self.req["Targets"].append(dict(URL=url, Branch="feature/points", SHA="b"*40, Source="test"))

    @patch.object(bridge, "docker_call", return_value=dict(success=True, label="healthy"))
    def test_member_only_no_ipaas(self, call):
        self.req["Targets"] = []
        self.add_member()
        with patch.object(self.client, "configure", side_effect=AssertionError):
            result = self.batch()
            self.assertTrue(result["Success"])
            self.assertEqual(result["Results"][0]["method"], "docker")
            self.assertIn("本机 Docker", result["Report"])
            self.assertIn("跳过", self.batch()["Report"])
        self.assertEqual(call.call_count, 3)
        self.assertEqual(self.client.posts, [])

    def test_mixed_parallel_and_failure(self):
        self.req["Targets"] = self.req["Targets"][:1]
        self.add_member()
        def deploy(item, minutes, check=False):
            if not check:
                self.client.barrier.wait()
            return dict(success=check, label="rollback")
        with patch.object(bridge, "docker_call", deploy):
            result = self.batch()
        self.assertFalse(result["Success"])
        self.assertEqual(self.client.posts, ["a"])
        self.assertEqual([r["success"] for r in result["Results"]], [True, False])
        self.assertIn("rollback", result["Report"])

    @patch.object(bridge, "docker_call", return_value=dict(success=False))
    def test_member_preflight_stops_batch(self, call):
        self.add_member()
        self.assertFalse(self.batch()["Success"])
        self.assertEqual(self.client.posts, [])
        self.req["Targets"][-1]["Branch"] = "main"
        with self.assertRaises(ValueError):
            self.batch()
        call.assert_called_once()

    def test_custom_deadline(self):
        self.req.update(IntervalSeconds=23, TimeoutMinutes=1)
        result = self.batch()
        self.assertEqual([r["elapsedSeconds"] for r in result["Results"]], [23, 60])
        self.assertIn("1 分钟未成功", result["Report"])

    def test_success_on_last_poll(self):
        self.req.update(IntervalSeconds=23, TimeoutMinutes=1)
        self.req["Targets"] = self.req["Targets"][:1]
        self.client.barrier = None
        with patch.object(self.client, "detail", side_effect=[3, 3, 4]) as detail:
            result = self.batch()
        self.assertTrue(result["Success"])
        self.assertEqual(result["Results"][0]["elapsedSeconds"], 60)
        self.assertEqual(detail.call_count, 3)

    def test_invalid_settings(self):
        for interval, minutes in [(0, 1), (61, 1), (20, 0), (5, 61), (301, 60), (10, True), (5.5, 3)]:
            self.req.update(IntervalSeconds=interval, TimeoutMinutes=minutes)
            with self.assertRaises(ValueError):
                self.batch()
        self.assertEqual(self.client.posts, [])

    def test_retry(self):
        res = self.batch()
        self.assertFalse(res["Success"])
        self.assertIn("流水线 2", res["Report"])
        self.client.results[2] = 4
        self.client.barrier = None
        self.assertTrue(self.batch()["Success"])
        self.assertTrue(self.batch()["Success"])
        self.assertCountEqual(self.client.posts, ["a", "b", "b"])

    def test_deadline(self):
        for i, expected in [(4, True), (3, False)]:
            now = [0]
            self.client.barrier = None
            self.client.results[1] = i
            jobs = self.journal.reserve(self.req, bridge.targets(self.req, self.catalog), self.client.plan(["a=feature/A"]))
            job = jobs[0]
            result = bridge.execute(self.client, self.journal, job, lambda m: None,
                                    lambda: now[0], lambda seconds: now.__setitem__(0, now[0]+seconds))
            self.assertEqual(result[-1], expected)
            self.assertEqual(now[0], 20 if expected else 720)
            self.req["Run"] += "x"

    def test_invalid(self):
        self.req["Targets"][1]["URL"] = "https://example.test/other.git"
        with self.assertRaises(KeyError):
            self.batch()
        self.assertEqual(self.client.posts, [])

    def test_lookup_error_resumes_original(self):
        with patch.object(self.client, "detail", side_effect=OSError):
            self.assertFalse(self.batch()["Success"])
        self.client.results[2] = 4
        self.assertTrue(self.batch()["Success"])
        self.assertCountEqual(self.client.posts, ["a", "b"])

    def test_unknown_submission(self):
        with patch.object(self.client, "request", side_effect=OSError):
            self.assertFalse(self.batch()["Success"])
        with self.assertRaises(RuntimeError):
            self.batch()
        self.assertEqual(self.client.posts, [])

    def test_preflight(self):
        with patch.object(self.client, "plan", side_effect=ValueError):
            with self.assertRaises(ValueError):
                self.batch()
        self.assertEqual(self.client.posts, [])
