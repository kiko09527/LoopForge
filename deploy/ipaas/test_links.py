import unittest
from unittest.mock import Mock
import bridge


class Links(unittest.TestCase):
    def test_branch(self):
        c = Mock()
        c.request.return_value = {"ID": 2, "name": "Feature-demo-user-p1111"}
        c.number.return_value = 2
        req = dict(Link=dict(service="demo", issueId="i", projectId="p", taskId=1,
                             keyword="p1111"), URL="test", Base="master")
        catalog = [dict(url="test", name="demo")]
        self.assertEqual(bridge.link_issue(req, catalog, c, {})["ID"], 2)
        c.request.assert_called_once_with("/v2/demo/branch", dict(
            category="Feature", tasks=[1], base="master", keyword="p1111"))
        req["URL"] = "test.git/"
        self.assertEqual(bridge.link_issue(req, catalog, c, {})["ID"], 2)
        req["URL"] = "other/test.git"
        with self.assertRaises(ValueError):
            bridge.link_issue(req, catalog, c, {})
        req["URL"] = "test"
        req["Base"] = "other"
        with self.assertRaises(ValueError):
            bridge.link_issue(req, catalog, c, {})

    def test_task(self):
        c = Mock()
        c.request.return_value = 49
        c.number = int
        cfg = dict.fromkeys("category priority director developer tester relater teamid".split(), 1)
        req = dict(Link=dict(issueId="i", projectId="p"), Title="Demo")
        self.assertEqual(bridge.link_issue(req, [], c, cfg), {"ID": 49})
        c.request.assert_called_once_with("/task/task", dict(cfg, title="Demo"))
        c.request.side_effect = TimeoutError()
        self.assertNotIn("Rejected", bridge.link_issue(req, [], c, cfg))
