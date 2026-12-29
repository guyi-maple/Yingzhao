"""Shared runtime for sample cases and MCP calls."""
import base64
import tempfile
import uuid
from pathlib import Path

from jsonschema import Draft202012Validator
from PIL import Image

from contract import scalar
from files import Files, mime
from isolation import run


def execute(files, program, tool, binding, params):
    Draft202012Validator(tool["inputSchema"]).validate(params)
    key = binding["file"]
    source = files.resolve(params[key]) if key else None
    values = {"$" + k: "/input" if k == key else scalar(v) for k, v in params.items()}
    output = binding["output"]
    if output:
        values["$output"] = "/out/" + output["name"]
    args = [values.get(x, x) for x in binding["args"]]
    folder = files.root / "output" / uuid.uuid4().hex
    folder.mkdir()
    text = run(program, args, folder, source)
    if not output:
        if any(folder.iterdir()):
            raise ValueError("出现意外文件")
        return {"text": text.strip()}
    path = folder / output["name"]
    if (list(folder.iterdir()) != [path] or path.is_symlink() or not path.is_file()
            or not path.stat().st_size or mime(path) != output["mime"]):
        raise ValueError("缺少有效的唯一产物")
    if output["mime"].startswith("image/"):
        with Image.open(path) as image:
            image.load()
    return files.register(path, path.name, output["mime"])


def verify(program, tool, binding, work):
    with tempfile.TemporaryDirectory(dir=work) as tmp:
        files = Files(Path(tmp))
        common = {}
        if key := binding["file"]:
            (files.root / "input/sample").write_bytes(base64.b64decode(binding["sample"], validate=True))
            common[key] = files.import_file("sample")
        for case in binding["tests"]:
            params = {**case["params"], **common}
            result = execute(files, program, tool, binding, params)
            if binding["output"]:
                path = files.resolve(result)
                if "rgb" not in case:
                    if path.read_bytes() != base64.b64decode(case["bytes"], validate=True):
                        raise ValueError("样例产物不符合预期")
                    continue
                with Image.open(path) as image:
                    actual = image.convert("RGB").getpixel((image.width // 2, image.height // 2))
                if any(abs(a-b) > 10 for a, b in zip(actual, case["rgb"], strict=True)):
                    raise ValueError(f"样例像素不符合预期：{actual}")
            elif result["text"] != case["text"]:
                raise ValueError("样例输出不符合预期")
