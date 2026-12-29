import base64
import asyncio
import os
import re
import subprocess
import sys
import tempfile
import unittest
from contextlib import contextmanager
from copy import deepcopy
from pathlib import Path
from unittest.mock import patch

import httpx
from mcp import ClientSession, StdioServerParameters
from mcp.client.stdio import stdio_client
from PIL import Image

from contract import check
from files import Files
from isolation import run
from provider import discover, version
from sync import report_for, sync, verify
from yingzhao import load

HERE = Path(__file__).resolve().parent
FFMPEG = Path("/usr/bin/ffmpeg")
WC = Path("/usr/bin/wc")
REPORT = {
    "program": "ffmpeg", "version": "ffmpeg version test",
    "help": [
        {"path": [], "args": ["-h"], "text": "usage: ffmpeg [options] -i infile"},
        {"path": ["full"], "args": ["-h", "full"],
         "text": "-ss time_off set start\n-vframes number set count\n-protocol_whitelist\n-format_whitelist"},
        {"path": ["encoder", "png"], "args": ["-h", "encoder=png"], "text": "Encoder png [PNG]"},
    ],
}


@contextmanager
def platform():
    jar = HERE.parents[1] / "target/yingzhao-0.1.0.jar"
    with subprocess.Popen(["java", "-jar", str(jar), "--server.port=0"],
                          stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True) as process:
        try:
            lines = []
            for line in process.stdout:
                lines.append(line)
                if match := re.search(r"Tomcat started on port (\d+)", line):
                    url = "http://127.0.0.1:" + match[1]
                if "Started Yingzhao in" in line:
                    yield url
                    return
            raise RuntimeError("".join(lines[-30:]))
        finally:
            process.terminate()


def submit(url, report):
    return httpx.post(url + "/tools/generate", json=report, trust_env=False).raise_for_status().json()


async def exercise(root):
    files = Files(root)
    folder = root / "input"
    if not (folder / "demo.mp4").exists():
        run(FFMPEG, ["-f", "lavfi", "-i", "testsrc2=size=320x180:duration=5",
                     "-c:v", "mpeg4", "/out/demo.mp4"], folder)
    (folder / "lines.txt").write_text("one\ntwo\nthree\n")
    params = StdioServerParameters(command=sys.executable, args=[
        str(HERE.parent / "yingzhao.py"), "--root", str(root), "serve"])
    async with stdio_client(params) as streams, ClientSession(*streams) as client:
        await client.initialize()
        tools = (await client.list_tools()).tools
        assert {t.name for t in tools} == {"import_file", "extract_frame", "count_lines"}
        assert all("bindings" not in t.model_dump() for t in tools)
        print("tools/list:", [t.name for t in tools])
        text = (await client.call_tool("import_file", {"name": "lines.txt"})).structuredContent
        result = await client.call_tool("count_lines", {"file": text})
        assert result.structuredContent == {"text": "3 /input"}, result
        print("count_lines:", result.structuredContent)
        video = (await client.call_tool("import_file", {"name": "demo.mp4"})).structuredContent
        args = {"video": video, "seconds": 3}
        previous = set((root / "output").iterdir())
        for bad in ({"video": video}, dict(args, seconds=-1), dict(args, output="/tmp/x"),
                    dict(args, video=text), dict(args, video=dict(video, id="0"*32)),
                    dict(args, video=dict(video, name="other.mp4"))):
            assert (await client.call_tool("extract_frame", bad)).isError, bad
        assert previous == set((root / "output").iterdir())
        images = []
        for _ in range(2):
            result = await client.call_tool("extract_frame", args)
            assert not result.isError, result.content
            path = files.resolve(result.structuredContent)
            with Image.open(path) as frame:
                frame.load()
                assert frame.size == (320, 180)
            images.append(path.read_bytes())
            print("extract_frame:", path)
        assert images[0] == images[1]
        missing = await client.call_tool("extract_frame", dict(args, seconds=10))
        assert missing.isError and "缺少有效" in missing.content[0].text, missing.content


class LocalTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name).resolve()

    def test_standard(self):
        def cli(program, args):
            if args == ["--version"]:
                return "example 1"
            if args == ["--help"]:
                raise ValueError()
            if args == ["-h"]:
                return "Available Commands:\n  a  first\n  a  duplicate\n  b  second\nExamples:\n  remove all"
            if len(args) == 2:
                return "Subcommands:\n  show  display"
            return "leaf"

        with patch("provider.run", side_effect=cli):
            report = discover(Path("/bin/example"), {})
        self.assertEqual([p["path"] for p in report["help"]],
                         [[], ["a"], ["b"], ["a", "show"], ["b", "show"]])
        with platform() as url:
            self.assertEqual(submit(url, report)["tools"], [])

    def test_configured_queries(self):
        def query(program, args):
            if args == ["-protocols"]:
                return "Protocols:\nInput:\n  file\nOutput:\n  file"
            if args == ["-bsfs"]:
                return "Bitstream filters:\nnull"
            if args[-1].endswith("s"):
                return "entries:\n V..... = Video\n V..... sample,alias examples"
            return "help"

        with platform() as url:
            profile = httpx.post(url + "/tools/profile", json={"program": "ffmpeg"},
                                 trust_env=False).json()
        with patch("provider.run", side_effect=query):
            pages = discover(FFMPEG, profile)["help"]
        self.assertEqual(len({tuple(p["args"]) for p in pages}), len(pages))
        self.assertEqual(len(pages), 10 + 5*2 + 2)
        with patch("provider.run", return_value="help"), self.assertRaises(ValueError):
            discover(FFMPEG, dict(profile, prefix=["/bin/sh"]))

    def test_failed_discovery(self):
        with patch("sync.discover", side_effect=ValueError("partial")), patch("sync.httpx.post") as post:
            with self.assertRaises(ValueError):
                sync(self.root, WC, "http://localhost")
            self.assertEqual(post.call_count, 1)
            self.assertTrue(post.call_args.args[0].endswith("/profile"))

    def test_no_program_specific_logic(self):
        for path in HERE.parent.glob("*.py"):
            self.assertNotRegex(path.read_text().lower(),
                                r"ffmpeg|extract_frame|count_lines|vframes|\bwc\b|frame[.]png")

    def test_redaction(self):
        info = deepcopy(REPORT)
        info["help"][0]["text"] += " /home/alice/file API_KEY=secret Bearer sensitive"
        text = report_for(info)["help"][0]["text"]
        for private in ("alice", "sensitive", "=secret"):
            self.assertNotIn(private, text)

    def test_rules(self):
        with platform() as url:
            candidate = submit(url, REPORT)
            check(candidate, REPORT)
            self.assertEqual(candidate, submit(url, REPORT))
            for token in ("-i ", "-ss ", "-vframes ", "Encoder png"):
                info = deepcopy(REPORT)
                for page in info["help"]:
                    page["text"] = page["text"].replace(token, "")
                self.assertEqual(submit(url, info)["tools"], [])
        tool = candidate["tools"][0]
        binding = candidate["bindings"]["extract_frame"]
        self.assertEqual(base64.b64decode(binding["sample"]), (HERE / "sample.mkv").read_bytes())
        for update in (dict(program="sh"), dict(version="bad"), dict(tools=[tool, tool]),
                       dict(tools=[dict(tool, inputSchema={})]), dict(tools=[]),
                       dict(bindings={}), dict(tools=[dict(tool, name="import_file")])):
            with self.assertRaises((ValueError, KeyError)):
                check(dict(candidate, **update), REPORT)
        for prefix in (["-y"], ["/bin/sh"], [";"], ["$bad"], ["../path"]):
            bad = dict(binding, args=prefix + binding["args"])
            with self.assertRaises(ValueError):
                check(dict(candidate, bindings={"extract_frame": bad}), REPORT)
        wrong = deepcopy(binding)
        wrong["tests"][0]["rgb"] = [0, 255, 0]
        with self.assertRaisesRegex(ValueError, "像素"):
            verify(FFMPEG, tool, wrong, self.root)

    def test_import(self):
        files = Files(self.root)
        folder = self.root / "input"
        (folder / "link").symlink_to("/etc/passwd")
        for name in ("../escape", "/etc/passwd", "link"):
            with self.assertRaises(ValueError):
                files.import_file(name)
        (folder / "x").write_text("original")
        original = files.import_file("x")
        (folder / "x").write_text("changed")
        self.assertNotEqual(original["id"], files.import_file("x")["id"])
        self.assertEqual(files.resolve(original).read_text(), "original")

    def test_sync_and_offline_mcp(self):
        info = dict(REPORT, version=version(FFMPEG))
        with platform() as url:
            sync(self.root, WC, url)
            with patch("sync.discover", return_value=info):
                sync(self.root, FFMPEG, url)
                published = self.root / "verified/programs/ffmpeg.json"
                old = published.read_bytes()
                with patch("sync.verify", side_effect=ValueError("bad case")), self.assertRaises(ValueError):
                    sync(self.root, FFMPEG, url)
                self.assertEqual(published.read_bytes(), old)
        with patch("yingzhao.version", return_value="changed"):
            self.assertEqual(load(self.root), {})
        asyncio.run(exercise(self.root))
        with platform() as url, patch("sync.discover", return_value=dict(info, help=info["help"][:1])):
            sync(self.root, FFMPEG, url)
            self.assertEqual(list(load(self.root)), ["count_lines"])

    def test_no_sandbox_no_fallback(self):
        with patch.dict(os.environ, PATH=""), self.assertRaises(FileNotFoundError):
            run(WC, ["--help"])
