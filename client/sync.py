"""One short-lived sync. Only a locally verified response is published."""
import json
import re

import httpx

from contract import check
from executor import verify
from files import write_json
from provider import discover, NAME


def redacted(text):
    text = re.sub(r"(?i)\b(?:https?|ftp)://\S+", "<url>", text)
    text = re.sub(r"(?i)\b(?:bearer\s+|[\w-]*(?:token|secret|password|api[_-]?key)"
                  r"\s*[:=]\s*)\S+", "<secret>", text)
    return re.sub(r"(?<![\w/])/(?!/)[^\s]+", "<path>", text)


def report_for(info):
    return dict(program=info["program"], version=redacted(info["version"]),
                help=[dict(page, text=redacted(page["text"])) for page in info["help"]])


def publish(root, program, info, post):
    work = root / "work" / program.name
    work.mkdir(parents=True, exist_ok=True)
    write_json(work / "provider.json", info)
    report = report_for(info)
    candidate = post("generate", report)
    write_json(work / "candidate.json", candidate)
    check(candidate, report)
    for tool in candidate["tools"]:
        verify(program, tool, candidate["bindings"][tool["name"]], work)
    published = root / "verified/programs"
    published.mkdir(parents=True, exist_ok=True)
    for other in published.glob("*.json"):
        if other.stem != program.name:
            existing = json.loads(other.read_text())["catalog"]["bindings"]
            if existing.keys() & candidate["bindings"].keys():
                raise ValueError("工具名与已发布程序重复")
    record = {"path": str(program), "version": info["version"], "catalog": candidate}
    write_json(published / (program.name + ".json"), record)
    return {"passed": True, "pages": len(info["help"]), "tools": list(candidate["bindings"])}


def sync(root, program, platform):
    if not NAME.fullmatch(program.name):
        raise ValueError("程序名称无效")
    work = root / "work" / program.name
    work.mkdir(parents=True, exist_ok=True)

    def post(endpoint, body):
        response = httpx.post(platform.rstrip("/") + "/tools/" + endpoint,
                              json=body, timeout=30, trust_env=False)
        response.raise_for_status()
        return response.json()

    try:
        profile = post("profile", {"program": program.name})
        info = discover(program, profile)
        result = publish(root, program, info, post)
        write_json(work / "result.json", result)
        return result
    except Exception as exc:
        write_json(work / "result.json", {"passed": False, "reason": str(exc)})
        raise
