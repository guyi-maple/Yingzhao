"""Fixed V0.2 benchmark. Run with PYTHONPATH=client and a dedicated test database."""
import argparse
import asyncio
import json
import os
import shutil
import subprocess
import sys
import tempfile
import wave
from contextlib import nullcontext
from pathlib import Path

from mcp import ClientSession, StdioServerParameters
from mcp.client.stdio import stdio_client
from PIL import Image

from files import Files
from sync import sync
from test_local import HERE, platform

HELP = {
    "ffmpeg": {
        "": "--help", "long": "-h long", "full": "-h full", "encoder": "-encoders",
        "encoder png": "-h encoder=png", "encoder pcm_s16le": "-h encoder=pcm_s16le",
        "muxer": "-muxers", "muxer wav": "-h muxer=wav",
        "filter": "-filters", "filter trim": "-h filter=trim",
    },
    "kubectl": {path: (path + " --help").strip() for path in (
        "", "config", "config current-context", "config get-clusters", "config view",
        "create", "create service", "create service clusterip", "create secret", "create secret generic")},
}

# Independent expectations, never supplied to the generator.
TOOLS = {
    "ffmpeg": {
        "extract_frame": ({"video": "object", "seconds": "number"},
                          "-ss $seconds -protocol_whitelist file -format_whitelist mov,matroska,webm "
                          "-i $video -vframes 1 $output", "image/png"),
        "extract_audio": ({"video": "object"}, "-i $video -vn $output", "audio/x-wav"),
        "trim_video": ({"video": "object", "duration": "number"}, "-i $video -t $duration $output", "video/mp4"),
    },
    "kubectl": {
        "current_context": ({"config": "object"}, "config current-context --kubeconfig $config", None),
        "list_clusters": ({"config": "object"}, "config get-clusters --kubeconfig $config", None),
    },
}

CASES = {
    "extract_frame": [({"seconds": 1}, (255, 0, 0)), ({"seconds": 3}, (0, 128, 0)),
                      ({"seconds": 5}, (0, 0, 255))],
    "extract_audio": [({}, 6)],
    "trim_video": [({"duration": 2}, 2), ({"duration": 4}, 4)],
    "current_context": [({}, "demo")],
    "list_clusters": [({}, "NAME\nlocal-test")],
}


def fixtures(root):
    files = Files(root)
    folder = root / "input"
    subprocess.run(["ffmpeg", "-loglevel", "error", "-i", HERE / "sample.mkv", "-f", "lavfi",
                    "-i", "sine=frequency=440:sample_rate=16000:duration=6", "-c:v", "copy",
                    "-c:a", "pcm_s16le", folder / "demo.mkv"], check=True)
    (folder / "config.json").write_text(json.dumps({
        "apiVersion": "v1", "kind": "Config", "current-context": "demo",
        "clusters": [{"name": "local-test", "cluster": {"server": "https://example.invalid"}}],
        "contexts": [{"name": "demo", "context": {"cluster": "local-test"}}],
    }))
    return files


def missing_help(program, pages):
    actual = {(tuple(p["path"]), tuple(p["args"])) for p in pages if p["text"].strip()}
    return [args for path, args in HELP[program].items() if (tuple(path.split()), tuple(args.split())) not in actual]


def mismatch(spec, binding, expected):
    if not spec or not binding:
        return "未发布或缺少绑定"
    types, args, mime = expected
    actual = {k: v["type"] for k, v in spec["properties"].items()}
    if actual != types:
        return f"输入类型不符 {actual}"
    if binding["args"] != args.split():
        return f"命令不符 {binding['args']}"
    if (binding["output"] or {}).get("mime") != mime:
        return "输出类型不符"
    return None


def verify(files, name, result, expected):
    if name in TOOLS["kubectl"]:
        if result["text"] != expected:
            raise ValueError(f"预期 {expected!r}，得到 {result['text']!r}")
        return
    path = files.resolve(result)
    if name == "extract_frame":
        with Image.open(path) as image:
            pixel = image.convert("RGB").getpixel((32, 32))
            if any(abs(a - b) > 10 for a, b in zip(pixel, expected)):
                raise ValueError(f"预期 {expected}，得到 {pixel}")
    elif name == "extract_audio":
        with wave.open(str(path)) as audio:
            if (audio.getnchannels(), audio.getframerate(), audio.getnframes()) != (1, 16000, expected * 16000):
                raise ValueError(f"音轨参数不符 {audio.getparams()}")
            pcm = memoryview(audio.readframes(audio.getnframes())).cast("h")
            crossings = sum(a <= 0 < b for a, b in zip(pcm, pcm[1:]))
            if abs(crossings / expected - 440) > 1:
                raise ValueError("音频频率不符")
    else:
        info = json.loads(subprocess.check_output(["ffprobe", "-v", "error", "-select_streams", "v:0",
                          "-show_entries", "stream=duration,width,height", "-of", "json", path]))
        video = info["streams"][0]
        if (video["width"], video["height"]) != (64, 64) or abs(float(video["duration"]) - expected) > 0.05:
            raise ValueError(f"裁剪后视频参数不符 {video}")


def metric(passed, total):
    return {"passed": passed, "total": total, "percent": round(100 * passed / total, 2) if total else None}


async def evaluate(root, client, files, report):
    published = {t.name: t.inputSchema for t in (await client.list_tools()).tools}
    for program, tools in TOOLS.items():
        row = report[program]
        path = root / "verified/programs" / (program + ".json")
        bindings = json.loads(path.read_text())["catalog"]["bindings"] if path.exists() else {}
        field, filename = ("video", "demo.mkv") if program == "ffmpeg" else ("config", "config.json")
        imported = await client.call_tool("import_file", {"name": filename})
        errors, failures, skipped = {}, {}, []
        passed = attempts = 0
        for name, expected in tools.items():
            actual = name if name in bindings else f"{program}_{name}"
            reason = mismatch(published.get(actual), bindings.get(actual), expected)
            if reason:
                errors[name] = reason
            for params, output in CASES[name]:
                case = f"{name} {params}"
                if reason or imported.isError:
                    skipped.append(case)
                    continue
                attempts += 1
                try:
                    result = await client.call_tool(actual, {field: imported.structuredContent, **params})
                    if result.isError:
                        raise ValueError(result.content[0].text)
                    verify(files, name, result.structuredContent, output)
                    passed += 1
                except Exception as error:
                    failures[case] = str(error)
        if imported.isError:
            row["import_error"] = imported.content[0].text
        row.update(tools=metric(len(tools) - len(errors), len(tools)), mismatches=errors,
                   calls=metric(passed, attempts), failures=failures, skipped=skipped)


async def run(root, url):
    report = {}
    for program, commands in HELP.items():
        row = report[program] = {}
        work = root / "work" / program / "provider.json"
        try:
            binary = shutil.which(program)
            if not binary:
                raise FileNotFoundError(program)
            row["rejected"] = sync(root, Path(binary).absolute(), url, HELP, regenerate=True)["rejected"]
        except Exception as error:
            row["sync_error"] = str(error)
        info = json.loads(work.read_text()) if work.exists() else {}
        pages = info.get("help", [])
        missing = missing_help(program, pages)
        row.update(version=info.get("version"), pages=len(pages), missing=missing,
                   help=metric(len(commands) - len(missing), len(commands)))

    config = root / "eval.toml"
    config.write_text('platform="http://localhost"\nprograms=' + json.dumps(list(HELP)))
    params = StdioServerParameters(command=sys.executable, args=[
        str(HERE.parent / "yingzhao.py"), "--root", str(root), "--config", str(config), "serve"])
    files = fixtures(root)
    async with stdio_client(params) as streams, ClientSession(*streams) as client:
        await client.initialize()
        await evaluate(root, client, files, report)
    return report


def summary(report):
    return {key: metric(sum(row[key]["passed"] for row in report.values()),
                        sum(row[key]["total"] for row in report.values())) for key in ("help", "tools", "calls")}


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--test-platform", help="独立测试平台地址，会重新生成并替换测试定义")
    args = parser.parse_args()
    if not args.test_platform and not os.getenv("SPRING_DATASOURCE_URL"):
        parser.error("请通过 SPRING_DATASOURCE_URL 指定独立测试库")
    server = nullcontext(args.test_platform) if args.test_platform else platform()
    with tempfile.TemporaryDirectory() as folder, server as url:
        report = asyncio.run(run(Path(folder).resolve(), url))
    totals = summary(report)
    print(json.dumps(dict(model="external" if args.test_platform else "stub", programs=report,
                          total=totals), ensure_ascii=False, indent=2))
    complete = all(m["total"] and m["passed"] == m["total"] for m in totals.values())
    sys.exit(0 if complete and not any(r["skipped"] for r in report.values()) else 1)
