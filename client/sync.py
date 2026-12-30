"""One short-lived sync. Only a locally verified response is published."""
import json
import re
import sys
from threading import Event, Thread
from time import monotonic

import httpx

from contract import check
from files import write_json
from provider import discover, version, NAME


def redacted(text):
    text = re.sub(r"(?i)\b(?:https?|ftp)://\S+", "<url>", text)
    text = re.sub(r"(?i)\b(?:bearer\s+|[\w-]*(?:token|secret|password|api[_-]?key)"
                  r"\s*[:=]\s*)\S+", "<secret>", text)
    return re.sub(r"(?<![\w/])/(?!/)[^\s]+", "<path>", text)


def report_for(info):
    return dict(program=info["program"], version=redacted(info["version"]),
                help=[dict(page, text=redacted(page["text"])) for page in info["help"]])


def publish(root, program, release, report, candidate, active):
    work = root / "work" / program.name
    write_json(work / "candidate.json", candidate)
    occupied = set()
    published = root / "verified/programs"
    published.mkdir(parents=True, exist_ok=True)
    for other in published.glob("*.json"):
        if other.stem != program.name and other.stem in active:
            catalog = json.loads(other.read_text())["catalog"]
            if catalog.get("format") == 2:
                occupied.update(catalog["bindings"])
    candidate = check(candidate, report, occupied)
    record = {"path": str(program), "version": release, "catalog": candidate}
    write_json(published / (program.name + ".json"), record)
    return {"passed": True, "pages": len(report.get("help", [])),
            "tools": list(candidate["bindings"]), "rejected": candidate["rejected"]}


def generate(post, report, regenerate):
    start = monotonic()
    stop = Event()
    key = {k: report[k] for k in ("program", "version")}

    def watch():
        while not stop.wait(5):
            try:
                stage = post("progress", key).get("stage")
            except (httpx.HTTPError, RuntimeError, ValueError, AttributeError):
                stage = None
            if not stop.is_set():
                print(f"{key['program']} {stage or '等待云端结果'}，已等待 {int(monotonic() - start)} 秒",
                      file=sys.stderr, flush=True)

    Thread(target=watch, daemon=True).start()
    try:
        result = post("generate", dict(report, regenerate=regenerate))
        print(f"{key['program']} 云端生成完成，耗时 {int(monotonic() - start)} 秒", file=sys.stderr)
        return result
    finally:
        stop.set()


def sync(root, program, platform, active=(), *, regenerate=False, profile=None):
    if not NAME.fullmatch(program.name):
        raise ValueError("程序名称无效")
    work = root / "work" / program.name
    work.mkdir(parents=True, exist_ok=True)

    def post(endpoint, body):
        timeout = {"generate": httpx.Timeout(None, connect=10), "progress": 2}.get(endpoint, 30)
        response = httpx.post(platform.rstrip("/") + "/tools/" + endpoint,
                              json=body, timeout=timeout, trust_env=False)
        if response.is_error and "json" in response.headers.get("content-type", ""):
            detail = response.json().get("detail")
            if detail:
                raise RuntimeError(f"{endpoint} HTTP {response.status_code}，{detail}")
        response.raise_for_status()
        return response.json()

    try:
        print(f"{program.name} 查询版本和云端定义", file=sys.stderr)
        release = version(program)
        report = {"program": program.name, "version": redacted(release)}
        candidate = {"miss": True} if regenerate else post("lookup", report)
        hit = not candidate.get("miss")
        if not hit:
            print(f"{program.name} 正在采集帮助", file=sys.stderr)
            info = discover(program, profile or {}, release)
            write_json(work / "provider.json", info)
            report = report_for(info)
            print(f"{program.name} 共 {len(info['help'])} 页，等待云端生成", file=sys.stderr)
            candidate = generate(post, report, regenerate)
        print(f"{program.name} 正在本地验证", file=sys.stderr)
        result = publish(root, program, release, report, candidate, active)
        result["cache_hit"] = hit
        write_json(work / "result.json", result)
        return result
    except Exception as exc:
        write_json(work / "result.json", {"passed": False, "reason": str(exc)})
        raise
