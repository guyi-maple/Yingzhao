import json
import tempfile
import unittest
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import AsyncMock

from evaluate import HELP, evaluate, metric, missing_help, summary


class EvaluationTest(unittest.IsolatedAsyncioTestCase):
    def test_help_requires_path_arguments_and_content(self):
        pages = [dict(path=path.split(), args=args.split(), text="help")
                 for path, args in HELP["kubectl"].items()]
        pages[0]["text"] = " "
        pages[1]["path"] = ["wrong"]
        pages[2]["args"] = ["--help"]
        self.assertEqual(missing_help("kubectl", pages),
                         ["--help", "config --help", "config current-context --help"])

    async def test_mismatch_skip_failure_and_weighted_totals(self):
        client = AsyncMock()
        schema = {"properties": {"config": {"type": "object"}}}
        names = ["kubectl_current_context", "list_clusters"]
        client.list_tools.return_value.tools = [SimpleNamespace(name=n, inputSchema=schema) for n in names]
        client.call_tool.return_value = SimpleNamespace(isError=False, structuredContent={"text": "wrong"})
        rows = {"ffmpeg": {"help": metric(1, 3)}, "kubectl": {"help": metric(1, 1)}}
        with tempfile.TemporaryDirectory() as tmp:
            folder = Path(tmp) / "verified/programs"
            folder.mkdir(parents=True)
            binding = {"args": ["config", "current-context", "--kubeconfig", "$config"], "output": None}
            (folder / "kubectl.json").write_text(json.dumps({"catalog": {"bindings": dict.fromkeys(names, binding)}}))
            await evaluate(Path(tmp), client, None, rows)
        self.assertIsNone(rows["ffmpeg"]["calls"]["percent"])
        self.assertEqual(len(rows["ffmpeg"]["skipped"]), 6)
        self.assertIn("命令不符", rows["kubectl"]["mismatches"]["list_clusters"])
        self.assertIn("wrong", rows["kubectl"]["failures"]["current_context {}"])
        self.assertEqual(summary(rows), {"help": metric(2, 4), "tools": metric(1, 5), "calls": metric(0, 1)})
