import json
from concurrent.futures import ThreadPoolExecutor
from uuid import uuid4
import model_stub
import asyncio
import os
import re
import subprocess
import sys
import tempfile
import unittest
from contextlib import contextmanager, redirect_stderr
from io import StringIO
from copy import deepcopy
from pathlib import Path
from unittest.mock import patch

import httpx
from mcp import ClientSession, StdioServerParameters
from mcp.client.stdio import stdio_client
from PIL import Image
from jsonschema import ValidationError

from contract import check
from executor import execute
from files import Files
from isolation import run
from provider import discover, version
from sync import report_for, sync
from yingzhao import load, configuration

HERE = Path(__file__).resolve().parent
FFMPEG = Path("/usr/bin/ffmpeg")
WC = Path("/usr/bin/wc")
REPORT = {
    "program": "ffmpeg", "version": "ffmpeg version test",
    "help": [
        {"path": [], "args": ["-h"], "text": "usage: ffmpeg [options] -i infile"},
        {"path": ["full"], "args": ["-h", "full"],
         "text": "-vn no video\n-t duration\n-ss time_off set start\n-vframes number set count\n-protocol_whitelist\n-format_whitelist"},
        {"path": ["encoder", "png"], "args": ["-h", "encoder=png"], "text": "Encoder png [PNG]"},
    ],
}


@contextmanager
def platform(model=True, path="/chat/completions"):
    stub = model_stub.start()
    env = dict(os.environ, YINGZHAO_MODEL="test", YINGZHAO_MODEL_KEY="test-only",
               YINGZHAO_MODEL_URL=f"http://127.0.0.1:{stub.server_port}{path}" if model else "")
    jar = HERE.parents[1] / "target/yingzhao-0.2.0.jar"
    with subprocess.Popen(["java", "-jar", str(jar), "--server.port=0"],
                          env=env, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True) as process:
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
            stub.shutdown()
            stub.server_close()


def submit(url, report):
    return httpx.post(url + "/tools/generate", json=report, trust_env=False).raise_for_status().json()


async def exercise(root):
    files = Files(root)
    folder = root / "input"
    (folder / "demo.mkv").write_bytes((HERE / "sample.mkv").read_bytes())
    (folder / "lines.txt").write_text("one\ntwo\nthree\n")
    config = root / "test.toml"
    config.write_text('platform="http://localhost"\nprograms=["wc","ffmpeg"]')
    params = StdioServerParameters(command=sys.executable, args=[
        str(HERE.parent / "yingzhao.py"), "--root", str(root), "--config", str(config), "serve"])
    async with stdio_client(params) as streams, ClientSession(*streams) as client:
        await client.initialize()
        tools = (await client.list_tools()).tools
        assert {t.name for t in tools} == {"import_file", "extract_frame", "count_lines", "trim_video", "extract_audio"}
        assert all("bindings" not in t.model_dump() for t in tools)
        print("tools/list:", [t.name for t in tools])
        text = (await client.call_tool("import_file", {"name": "lines.txt"})).structuredContent
        result = await client.call_tool("count_lines", {"file": text})
        assert result.structuredContent == {"text": "3 /input"}, result
        print("count_lines:", result.structuredContent)
        video = (await client.call_tool("import_file", {"name": "demo.mkv"})).structuredContent
        args = {"video": video, "seconds": 3}
        previous = set((root / "output").iterdir())
        for bad in ({"video": video}, dict(args, seconds=-1), dict(args, output="/tmp/x"),
                    dict(args, video=text), dict(args, video=dict(video, id="0"*32)),
                    dict(args, video=dict(video, name="other.mp4"))):
            assert (await client.call_tool("extract_frame", bad)).isError, bad
        assert previous == set((root / "output").iterdir())
        for second, color in [(1, (255, 0, 0)), (3, (0, 128, 0)), (5, (0, 0, 255))]:
            result = await client.call_tool("extract_frame", dict(args, seconds=second))
            assert not result.isError, result.content
            path = files.resolve(result.structuredContent)
            with Image.open(path) as frame:
                pixel = frame.convert("RGB").getpixel((32, 32))
                assert all(abs(a - b) < 10 for a, b in zip(pixel, color)), pixel
            print("extract_frame:", path)
        clip = await client.call_tool("trim_video", {"video": video, "duration": 1.5})
        assert not clip.isError, clip.content
        assert files.resolve(clip.structuredContent).stat().st_size > 0
        frame = await client.call_tool("extract_frame", {"video": clip.structuredContent, "seconds": 0})
        assert not frame.isError, frame.content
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


    def test_grouped_commands(self):
        root = ("Basic Commands (Beginner):\n  create  Create a file\n"
                "Deploy Commands:\n  rollout  Manage deployments\n"
                "           continuation of a description\nExamples:\n  ignore example")
        def cli(program, args):
            if args == ["--help"]:
                return root
            if args == ["rollout", "--help"]:
                return "Available Commands:\n  status  Show state"
            return "leaf"

        with patch("provider.run", side_effect=cli):
            pages = discover(Path("/bin/example"), {}, "test")["help"]
        self.assertEqual([p["path"] for p in pages], [[], ["create"], ["rollout"], ["rollout", "status"]])

    def test_configured_queries(self):
        def query(program, args):
            if args == ["--help"]:
                return ("-h full -- more\n-h type=name -- choose module/item\n"
                        "-modules show modules\n-items list items")
            if args == ["-modules"]:
                return "Modules:\n V..... = Video\n V..... sample,alias examples"
            if args == ["-items"]:
                return "Items:\n  file\n  file"
            return "help"

        profile = dict(prefix=[], help="-h", separator="=", topics=["full"],
                       lists={"item": {"flag": "-items", "column": 0}})
        with patch("provider.run", side_effect=query):
            pages = discover(Path("example"), {}, "1")["help"]
            self.assertEqual([p["path"] for p in pages], [[], ["full"], ["module"], ["module", "sample"],
                                                          ["module", "alias"], ["item"], ["item", "file"]])
            self.assertEqual(len(discover(Path("example"), profile, "1")["help"]), 3)
            with self.assertRaises(ValueError):
                discover(Path("example"), dict(profile, prefix=["/bin/sh"]), "1")

    def test_upstream_error(self):
        with patch("sync.version", return_value="unavailable-" + uuid4().hex), platform(path="/") as url:
            with self.assertRaisesRegex(RuntimeError, "502.*上游模型服务返回 HTTP 503"):
                sync(self.root, WC, url)

    def test_failed_discovery(self):
        with patch("sync.discover", side_effect=ValueError("partial")), patch("sync.httpx.post") as post:
            post.return_value.json.return_value = {"miss": True}
            with self.assertRaises(ValueError):
                sync(self.root, WC, "http://localhost")
            self.assertEqual(post.call_count, 1)
            self.assertTrue(post.call_args.args[0].endswith("/lookup"))

    def test_no_program_specific_logic(self):
        main = HERE.parents[1] / "src/main"
        for path in [*HERE.parent.glob("*.py"), *main.rglob("*.java"), *main.rglob("*.txt")]:
            self.assertNotRegex(path.read_text().lower(),
                                r"ffmpeg|kubectl|extract_frame|extract_audio|trim_video|current_context|list_clusters|count_lines|vframes|\bwc\b|frame[.]png")

    def test_redaction(self):
        info = deepcopy(REPORT)
        info["help"][0]["text"] += " /home/alice/file API_KEY=secret Bearer sensitive"
        text = report_for(info)["help"][0]["text"]
        for private in ("alice", "sensitive", "=secret"):
            self.assertNotIn(private, text)

    def test_generation_and_cache(self):
        report = dict(REPORT, version=uuid4().hex)
        model_stub.Model.calls.clear()
        with platform(path="") as url:
            with ThreadPoolExecutor(2) as pool:
                a, b = pool.map(lambda _: submit(url, report), range(2))
            self.assertEqual(a, b)
            self.assertEqual(len(model_stub.Model.calls), 1)
            self.assertIn("-ss time_off", model_stub.Model.calls[0])
            check(a, report)
            self.assertEqual(a, submit(url, report))
            submit(url, dict(report, version=uuid4().hex))
            self.assertEqual(len(model_stub.Model.calls), 2)
            for kind, reason in (("bad-template", "命令参数"), ("no-tools", "没有可用工具"), ("unavailable", "503")):
                key = dict(program="wc", version=kind + uuid4().hex)
                res = httpx.post(url + "/tools/generate", json=dict(key, help=REPORT["help"]), trust_env=False)
                self.assertEqual(res.status_code, 502)
                self.assertIn(reason, res.json()["detail"])
                self.assertIn("miss", httpx.post(url + "/tools/lookup", json=key, trust_env=False).json())
        with platform(model=False) as url:
            self.assertEqual(a, submit(url, report))
            self.assertEqual(a, httpx.post(url + "/tools/lookup", json={
                "program": "ffmpeg", "version": report["version"]}, trust_env=False).json())
        candidate = a
        tool = next(t for t in candidate["tools"] if t["name"] == "extract_frame")
        binding = candidate["bindings"]["extract_frame"]
        self.assertEqual(set(candidate["bindings"]), {"extract_frame", "trim_video", "extract_audio"})
        self.assertIn("unsafe", candidate["rejected"][0])
        self.assertEqual(len(check(dict(a, tools=[{}, tool]), report)["tools"]), 1)
        for update in (dict(program="sh"), dict(version="bad"),
                       dict(tools=[dict(tool, inputSchema={})]), dict(tools=[]),
                       dict(bindings={}), dict(tools=[dict(tool, name="import_file")])):
            with self.assertRaises((ValueError, KeyError)):
                check(dict(candidate, **update), report)
        for prefix in (["-y"], ["/bin/sh"], [";"], ["$bad"], ["../path"]):
            bad = dict(binding, args=prefix + binding["args"])
            with self.assertRaises(ValueError):
                check(dict(candidate, bindings={"extract_frame": bad}), report)

    def test_long_help_and_regeneration(self):
        report = dict(program="wc", version=uuid4().hex, help=[dict(path=[], args=["-h"],
                      text="manual\n" * 10000 + "END_MARKER --lines")])
        model_stub.Model.calls.clear()
        with platform() as url:
            a = submit(url, report)
            self.assertEqual(len(model_stub.Model.calls), 2)
            self.assertNotIn("END_MARKER", model_stub.Model.calls[0])
            self.assertIn("--lines", model_stub.Model.calls[0])
            self.assertIn("END_MARKER", model_stub.Model.calls[-1])
            long = deepcopy(REPORT)
            long["version"] = uuid4().hex
            long["help"].extend(dict(path=[f"part{i}"], args=[], text="summary " + "x" * 200 + " UNRELATED")
                                for i in range(800))
            long["help"].append(dict(path=["last_command"], args=[], text="last summary " + "y" * 200 + " REQUESTED"))
            long["help"][0]["text"] += " -t value" + " help" * 19000
            model_stub.Model.calls.clear()
            self.assertEqual(set(submit(url, long)["bindings"]), {"extract_frame", "trim_video", "extract_audio"})
            self.assertEqual(len(model_stub.Model.calls), 2)
            overview, context = model_stub.Model.calls
            self.assertEqual(context.count("\n目标 "), 3)
            self.assertLess(len(overview), 24100)
            self.assertIn("last_command", overview)
            self.assertNotIn("REQUESTED", overview)
            self.assertIn("REQUESTED", context)
            self.assertNotIn("UNRELATED", context)
            for text in ("no-tools", "bad-template", "unavailable"):
                with self.assertRaises(httpx.HTTPStatusError):
                    submit(url, dict(report, regenerate=True, help=[dict(path=[], text=text)]))
                self.assertEqual(a, submit(url, report))
            new = submit(url, dict(report, regenerate=True, help=[dict(path=[], text="new-name --lines")]))
            self.assertIn("new_lines", new["bindings"])
            self.assertEqual(new, submit(url, report))

    def test_batches_and_progress(self):
        stub = model_stub.Model
        stub.calls.clear()
        stub.gate.clear()
        stub.busy.clear()
        stub.peak = 0
        key = dict(program="wc", version="batch-test-" + uuid4().hex)
        report = dict(key, help=[dict(path=[], args=[], text="--lines" + " manual" * 5000)])
        with platform() as url, ThreadPoolExecutor(1) as pool:
            def stage():
                return httpx.post(url + "/tools/progress", json=key, trust_env=False).json()["stage"]

            log = StringIO()
            with patch("sync.version", return_value=key["version"]), patch("sync.discover", return_value=report), redirect_stderr(log):
                future = pool.submit(sync, self.root, WC, url)
                try:
                    self.assertTrue(stub.busy.wait(5))
                    self.assertIn("0/4", stage())
                    from time import sleep
                    sleep(5.5)
                    self.assertIn("0/4", log.getvalue())
                finally:
                    stub.gate.set()
                result = future.result(timeout=5)
            self.assertEqual(stub.peak, 3)
            self.assertEqual(len(stub.calls), 5)
            self.assertEqual(len(result["tools"]), 9)
            self.assertIn("503", result["rejected"][0])
            self.assertEqual(stage(), "")
            previous = submit(url, report)
            report["help"][0]["text"] = "fail-all " + report["help"][0]["text"]
            with self.assertRaises(httpx.HTTPStatusError):
                submit(url, dict(report, regenerate=True))
            self.assertEqual(stage(), "")
            self.assertEqual(previous, submit(url, report))

    def test_regenerate_cli(self):
        config = self.root / "test.toml"
        with platform() as url:
            config.write_text(f'platform="{url}"\nprograms=["wc","seq"]')
            for args, expected in [(["wc"], ["wc"]), ([], ["wc", "seq"])]:
                model_stub.Model.calls.clear()
                subprocess.run([sys.executable, str(HERE.parent / "yingzhao.py"), "--config", str(config),
                                "--root", str(self.root), "sync", "--regenerate", *args], check=True)
                self.assertEqual([x.split()[0] for x in model_stub.Model.calls], expected)

    def test_generic_parameters(self):
        binary = Path("/usr/bin/seq")
        with platform(path="/v1/") as url:
            sync(self.root, binary, url)
            programs = {x: Path("/usr/bin") / x for x in ("echo", "cat")}
            for program in programs.values():
                sync(self.root, program, url)
        registry = load(self.root, programs)
        files = Files(self.root)
        self.assertEqual(execute(files, *registry["say"], {"message": "hello world"}), {"text": "hello world"})
        for bad in ["--help", "/tmp/abc", "@args"]:
            with self.assertRaises(ValidationError):
                execute(files, *registry["say"], {"message": bad})
        for name in ("a", "b"):
            (self.root / "input" / name).write_text(name + "\n")
        params = {name: files.import_file(name) for name in ("a", "b")}
        for number, expected in [(False, "a\nb"), (True, "1\ta\n     2\tb")]:
            self.assertEqual(execute(files, *registry["join_files"], dict(params, number=number))["text"], expected)
        tool = load(self.root, {"seq": binary})["sequence"]
        self.assertEqual(execute(Files(self.root), *tool, {"last": 3, "separator": "B"}),
                         {"text": "1B2B3"})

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
        programs = {"wc": WC, "ffmpeg": FFMPEG}
        with platform() as url:
            sync(self.root, WC, url)
            with patch("sync.discover", return_value=info):
                sync(self.root, FFMPEG, url)
            published = self.root / "verified/programs/ffmpeg.json"
            old = published.read_bytes()
            invalid = dict(info, help=[dict(path=[], args=[], text="no-tools")])
            with patch("sync.discover", return_value=invalid), self.assertRaises(RuntimeError):
                sync(self.root, FFMPEG, url, regenerate=True)
            self.assertEqual(published.read_bytes(), old)
            legacy = json.loads(old)
            del legacy["catalog"]["format"]
            published.write_text(json.dumps(legacy))
            self.assertEqual(load(self.root, {"ffmpeg": FFMPEG}), {})
            sync(self.root, FFMPEG, url)
            with patch("sync.discover", side_effect=AssertionError("cache miss")):
                result = sync(self.root / "second-client", WC, url)
                self.assertTrue(result["cache_hit"])
                self.assertEqual(result["pages"], 0)
        with patch("yingzhao.version", return_value="changed"):
            self.assertEqual(load(self.root, programs), {})
        asyncio.run(exercise(self.root))
        config = self.root / "local.toml"
        config.write_text('platform="http://localhost"\nprograms=["wc"]')
        self.assertEqual(list(load(self.root, configuration(config)[1])), ["count_lines"])
        self.assertEqual(load(self.root, {}), {})

    def test_no_sandbox_no_fallback(self):
        with patch.dict(os.environ, PATH=""), self.assertRaises(FileNotFoundError):
            run(WC, ["--help"])
