"""Help discovery using standard conventions or a user profile."""
import hashlib
import re
import sys
from collections import deque

from isolation import run

NAME = re.compile(r"[A-Za-z0-9_][A-Za-z0-9_+.-]*")
FLAG = re.compile(r"--?[A-Za-z][A-Za-z0-9_-]*")


def version(program):
    for flag in ("--version", "-version"):
        try:
            text = run(program, [flag]).strip()
            if text:
                return text.splitlines()[0]
        except ValueError:
            pass
    return "sha256:" + hashlib.sha256(program.read_bytes()).hexdigest()


def commands(text):
    active = False
    indent = None
    for line in text.splitlines():
        if not line.strip():
            continue
        if not line[0].isspace():
            active = re.fullmatch(r"(?:[\w -]+ )?(?:sub)?commands(?: \([^)]*\))?:?",
                                  line.strip(), re.IGNORECASE)
            indent = None
        elif active:
            width = len(line) - len(line.lstrip())
            if indent is None:
                indent = width
            if width != indent:
                continue
            name = line.split()[0].rstrip(",")
            if NAME.fullmatch(name) and name != "help":
                yield name


def standard(query):
    queue = deque([()])
    seen = set()
    while queue:
        path = queue.popleft()
        if path in seen:
            continue
        if len(path) > 12 or len(seen) >= 2048:
            raise ValueError("帮助层级或数量超限")
        seen.add(path)
        for args in ([*path, "--help"], [*path, "-h"], ["help", *path]):
            try:
                text = query(path, args)
                break
            except ValueError:
                continue
        else:
            raise ValueError(f"无法读取帮助：{path}")
        for name in commands(text):
            queue.append((*path, name))


def profile_queries(profile, query):
    prefix = profile["prefix"]
    help_flag = profile["help"]
    separator = profile["separator"]
    if help_flag not in ("-h", "--help", "help") or separator not in ("=", ":", " "):
        raise ValueError("非法帮助查询格式")
    if not all(FLAG.fullmatch(x) for x in prefix):
        raise ValueError("非法查询前缀")
    for topic in profile["topics"]:
        if topic and not NAME.fullmatch(topic):
            raise ValueError("非法主题")
        query((topic,) if topic else (), [*prefix, help_flag] + ([topic] if topic else []))
    for category, entry in profile["lists"].items():
        flag, column = entry["flag"], entry["column"]
        if not NAME.fullmatch(category) or not FLAG.fullmatch(flag) or column not in (0, 1, "auto"):
            raise ValueError("非法枚举配置")
        lines = query((category,), [*prefix, flag]).splitlines()
        if column == "auto":
            # Listings with a flag column have a legend; simple lists have a heading.
            start = next((i for i, line in enumerate(lines) if line.rstrip().endswith(":")), None)
            if start is None:
                raise ValueError(f"无法识别列表标题：{category}")
            lines = lines[start + 1:]
            column = int(any(" = " in line for line in lines[:12]))
        else:
            lines = lines[1:]
        names = {}
        for line in lines:
            fields = line.split()
            if len(fields) <= column or fields[column] == "=" or (column == 0 and line.endswith(":")):
                continue
            for name in fields[column].split(","):
                if not NAME.fullmatch(name):
                    raise ValueError(f"非法主题名称：{name}")
                names[name] = None
        if not names:
            raise ValueError(f"枚举为空：{category}")
        for name in names:
            topic = [category, name] if separator == " " else [category + separator + name]
            query((category, name), [*prefix, help_flag, *topic])


def discover(program, profile, release=None):
    release = release or version(program)
    pages = {}

    def query(path, args):
        key = tuple(args)
        if key not in pages:
            try:
                text = run(program, args)
                if not text.strip():
                    raise ValueError("空帮助")
            except ValueError as exc:
                raise ValueError(f"{args}: {exc}") from exc
            pages[key] = dict(path=list(path), args=args, text=text)
            if len(pages) % 100 == 0:
                print(f"{program.name} 已采集 {len(pages)} 页帮助", file=sys.stderr)
        return pages[key]["text"]

    if profile:
        profile_queries(profile, query)
    else:
        standard(query)
        root = next(iter(pages.values()))["text"]
        extended = extra_topics(root)
        if extended:
            profile_queries(extended, query)
    return dict(program=program.name, version=release, help=list(pages.values()))


def extra_topics(text):
    """Follow documented help topics and named lists, never example commands."""
    topic = re.search(r"(?m)^\s*(-h|--help)\s+\w+=\w+\s+.*?([a-z]+(?:/[a-z]+)+)\s*$", text)
    if not topic:
        return None
    flag, categories = topic.groups()
    topics = re.findall(r"(?m)^\s*" + flag + r"\s+([a-z]+)\s+--\s+", text)
    lists = {}
    for category in categories.split("/"):
        match = re.search(r"(?m)^\s*(--?" + category + r"s)\s+(?:show|list)\b", text)
        if match:
            lists[category] = {"flag": match[1], "column": "auto"}
    return dict(prefix=[], help=flag, separator="=", topics=topics, lists=lists)
