"""在无图形环境中用真实 HTTPResponse 测试 Linux 助手的下载保存逻辑。"""
import ast
import hashlib
import http.client
import io
import os
from pathlib import Path
import re
import tempfile
import threading
import unittest
from unittest.mock import Mock, patch


# linux.py 启动时会创建 Tk 窗口，这里只加载与下载相关的函数。
script = Path(__file__).resolve().parents[1] / "linux.py"
module = ast.parse(script.read_text(encoding="utf-8"))
module.body = [node for node in module.body if isinstance(node, ast.FunctionDef)
               and node.name in ("save_release", "retry_download")]
exec(compile(module, str(script), "exec"))


class DownloadTest(unittest.TestCase):
    data = b"test payload" * 32768
    entry = dict(Name="sample.bin", Size=len(data), SHA256=hashlib.sha256(data).hexdigest())

    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.dest = Path(folder.name) / "sample.bin"
        self.stop = threading.Event()

    def receive(self, body):
        def request(params, receiver):
            headers = f"HTTP/1.1 200 OK\r\nContent-Length: {len(self.data)}\r\n\r\n"
            stream = io.BytesIO(headers.encode() + body)
            sock = Mock()
            sock.makefile.return_value = stream
            with http.client.HTTPResponse(sock) as response:
                response.begin()
                receiver(response)

        with patch.dict(globals(), asset_request=request):
            save_release({}, self.entry, self.dest, self.stop, lambda n: None)

    def test_short_body(self):
        with self.assertRaises(ConnectionError):
            self.receive(self.data[:-1])
        self.assertEqual(list(self.dest.parent.iterdir()), [])

    def test_retry_recovers(self):
        chunks = iter([self.data[:131072], self.data[:-1], self.data])
        retries = []
        with patch.object(self.stop, "wait", return_value=False):
            retry_download(lambda: self.receive(next(chunks)), self.stop, retries.append)
        self.assertEqual(retries, [1, 2])
        self.assertEqual(self.dest.read_bytes(), self.data)
        self.assertEqual(list(self.dest.parent.iterdir()), [self.dest])

    def test_retry_limit(self):
        retries = []
        with patch.object(self.stop, "wait", return_value=False):
            with self.assertRaises(ConnectionError):
                retry_download(lambda: self.receive(b""), self.stop, retries.append)
        self.assertEqual(retries, [1, 2])
        self.assertEqual(list(self.dest.parent.iterdir()), [])

    def test_bad_digest_and_cancel(self):
        with self.assertRaises(ValueError):
            retry_download(lambda: self.receive(b"!" + self.data[1:]), self.stop, self.fail)
        self.stop.set()
        with self.assertRaises(ValueError):
            retry_download(lambda: self.receive(self.data), self.stop, self.fail)
        self.assertEqual(list(self.dest.parent.iterdir()), [])

    def test_no_overwrite(self):
        self.receive(self.data)
        self.assertEqual(self.dest.read_bytes(), self.data)
        with self.assertRaises(FileExistsError):
            self.receive(self.data)


if __name__ == "__main__":
    unittest.main()
