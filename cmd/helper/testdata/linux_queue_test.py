"""在无图形环境下检查 Linux 桌面操作与后台结果的调度。"""
import ast
from pathlib import Path
import queue
import unittest
from unittest.mock import Mock


class QueueTest(unittest.TestCase):
    def setUp(self):
        script = Path(__file__).resolve().parents[1] / "linux.py"
        module = ast.parse(script.read_text(encoding="utf-8"))
        module.body = [node for node in module.body if isinstance(node, ast.FunctionDef)
                       and node.name in ("act", "task_action", "poll")]
        self.jobs, self.results = queue.Queue(), queue.Queue()
        self.ui = dict(jobs=self.jobs, results=self.results, root=Mock(), handle=Mock(),
                       pending=0)
        exec(compile(module, str(script), "exec"), self.ui)

    def finish(self, event, error=""):
        self.results.put((event, {}, error))
        self.ui["poll"]()

    def test_repeated_status(self):
        self.ui["act"]("status")
        self.assertEqual(self.jobs.get_nowait()[0], "status")
        self.finish("status")
        self.ui["act"]("forward-list")
        self.assertFalse(self.jobs.empty(), "首次轮询后未恢复刷新")

    def test_inflight(self):
        self.ui["task_action"]("forward-probe", id="test")
        self.ui["task_action"]("task-list")
        self.jobs.get_nowait()
        self.jobs.get_nowait()
        self.finish("forward-probe", "timeout")
        self.ui["act"]("status")
        self.assertTrue(self.jobs.empty(), "另一个请求仍在执行")
        self.finish("task-list")
        self.ui["act"]("status")
        self.assertFalse(self.jobs.empty(), "所有请求已结束，应允许继续")

    def test_devices_live(self):
        script = Path(__file__).resolve().parents[1] / "linux.py"
        module = ast.parse(script.read_text(encoding="utf-8"))
        module.body = [node for node in module.body if isinstance(node, ast.FunctionDef)
                       and node.name == "devices"]
        win, view = Mock(), Mock()
        current = dict(Online=True, Generation=1, Devices=[
            dict(Local=True, Name="工作站", Transport="ws", Services=1)])
        ui = dict(tk=Mock(), ttk=Mock(), root=Mock(), field=Mock(), line=Mock(),
                  current=current, button=Mock())
        ui["tk"].Toplevel.return_value = win
        ui["ttk"].Treeview.return_value = view
        view.get_children.return_value = []
        exec(compile(module, str(script), "exec"), ui)
        ui["devices"]()
        self.assertEqual(view.insert.call_args.kwargs["values"], ("本机 · 工作站", "WebSocket", 1))
        current["Devices"] = [dict(Local=False, Name="电脑", Transport="http", Services=2)]
        win.after.call_args.args[1]()
        self.assertEqual(view.insert.call_args.kwargs["values"], ("电脑", "HTTP 备用", 2))
        current["Generation"] = 2
        win.after.call_args.args[1]()
        win.destroy.assert_called_once()

    def test_followup(self):
        self.ui["act"]("status")
        self.jobs.get_nowait()
        self.ui["handle"] = lambda *_: self.ui["act"]("connect")
        self.finish("status")
        self.assertFalse(self.jobs.empty(), "设备确认后应允许发起连接")


if __name__ == "__main__":
    unittest.main()
