"""Immutable imports and local output references."""
import json
import os
import re
import shutil
import subprocess
import uuid
from pathlib import Path


def write_json(path, value):
    tmp = path.with_suffix(".tmp")
    tmp.write_text(json.dumps(value, ensure_ascii=False, indent=2) + "\n")
    tmp.replace(path)


def mime(path):
    return subprocess.check_output(
        ["file", "--brief", "--mime-type", "--", str(path)], text=True, timeout=5
    ).strip()


class Files:
    def __init__(self, root):
        self.root = root
        for folder in ("input", "files", "output"):
            (root / folder).mkdir(parents=True, exist_ok=True)

    def register(self, path, name, mime):
        # Every import and every run has its own immutable directory.
        ref = dict(id=path.parent.name, name=name, size=path.stat().st_size,
                   contentType=mime, location={"type": "node", "peerId": "local"})
        write_json(path.parent / "ref.json", ref)
        return ref

    def import_file(self, name):
        if not name or Path(name).name != name or name in (".", ".."):
            raise ValueError("需要输入目录内的文件名")
        path = self.root / "input" / name
        if not path.is_file() or path.is_symlink():
            raise ValueError("仅可导入普通文件")
        with os.fdopen(os.open(path, os.O_RDONLY | os.O_NOFOLLOW), "rb") as src:
            folder = self.root / "files" / uuid.uuid4().hex
            folder.mkdir()
            with (folder / "data").open("xb") as dst:
                shutil.copyfileobj(src, dst)
        return self.register(folder / "data", name, mime(folder / "data"))

    def resolve(self, ref):
        key = ref["id"]
        if not re.fullmatch("[0-9a-f]{32}", key):
            raise ValueError("无效文件 ID")
        for base in ("files", "output"):
            folder = self.root / base / key
            if not (folder / "ref.json").is_file():
                continue
            record = json.loads((folder / "ref.json").read_text())
            if record != ref:
                raise ValueError("文件引用与登记不符")
            path = folder / ("data" if base == "files" else record["name"])
            if (path.resolve() != path or path.parent != folder or not path.is_file()
                    or path.stat().st_size != record["size"] or mime(path) != record["contentType"]):
                raise ValueError("文件已变化")
            return path
        raise ValueError("文件引用不存在")
