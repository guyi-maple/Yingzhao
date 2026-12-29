"""Platform-owned adapters. No client-side software registry."""
import base64
import re
from pathlib import Path


def profile(program):
    if program != "ffmpeg":
        return {}
    return {
        "prefix": ["-hide_banner"], "help": "-h", "separator": "=", "topics": ["", "long", "full"],
        "lists": {name: {"flag": "-" + name + "s", "column": int(name not in ("protocol", "bsf"))}
                  for name in ("decoder", "encoder", "muxer", "demuxer", "filter", "bsf", "protocol")},
    }


def schema(**fields):
    return {"type": "object", "properties": fields, "required": list(fields),
            "additionalProperties": False}


def file_ref(types):
    return schema(id={"type": "string", "pattern": "^[0-9a-f]{32}$"},
                  name={"type": "string"}, size={"type": "integer", "minimum": 0},
                  contentType={"type": "string", "enum": types},
                  location=schema(type={"const": "node"}, peerId={"const": "local"}))


def generate(report):
    program, version = report["program"], report["version"]
    if not isinstance(program, str) or not isinstance(version, str) or not report["help"]:
        raise ValueError("缺少程序、版本或帮助")
    pages = {tuple(page["path"]): page["text"] for page in report["help"]}
    root, full = pages.get((), ""), pages.get(("full",), "")
    tools, bindings = [], {}
    if (program == "ffmpeg" and re.search(r"^usage: .*?-i\s+infile", root, re.M)
            and re.search(r"^-ss\s+time_off\s+", full, re.M)
            and re.search(r"^-vframes\s+number\s+", full, re.M)
            and pages.get(("encoder", "png"), "").startswith("Encoder png ")):
        tools.append({
            "name": "extract_frame", "description": "从视频指定秒数截取一张 PNG 图片",
            "inputSchema": schema(video=file_ref(["video/mp4", "video/x-matroska"]),
                                  seconds={"type": "number", "minimum": 0}),
        })
        sample = Path(__file__).with_name("sample.mkv").read_bytes()
        bindings["extract_frame"] = {
            "file": "video",
            "args": ["-ss", "$seconds", "-protocol_whitelist", "file", "-format_whitelist",
                     "mov,matroska,webm", "-i", "$video", "-vframes", "1", "$output"],
            "output": {"name": "frame.png", "mime": "image/png"},
            "sample": base64.b64encode(sample).decode(),
            "tests": [{"params": {"seconds": t}, "rgb": color} for t, color in
                      [(1, [253, 0, 0]), (3, [0, 127, 0]), (5, [0, 0, 254])]],
        }
    if program == "wc" and "--lines" in root and "FILE" in root:
        tools.append({"name": "count_lines", "description": "统计文本文件中的换行符数量",
                      "inputSchema": schema(file=file_ref(["text/plain"]))})
        bindings["count_lines"] = {
            "file": "file", "args": ["--lines", "$file"], "output": None,
            "sample": base64.b64encode(b"one\ntwo\n").decode(),
            "tests": [{"params": {}, "text": "2 /input"}],
        }
    return dict(program=program, version=version, tools=tools, bindings=bindings)
