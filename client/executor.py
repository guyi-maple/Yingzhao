"""Execute a validated binding without a shell."""
import uuid

from jsonschema import Draft202012Validator

from contract import scalar
from files import Files, mime
from isolation import run


def execute(files, program, tool, binding, params):
    Draft202012Validator(tool["inputSchema"]).validate(params)
    sources = [files.resolve(params[key]) for key in binding["files"]]
    values = {"$" + key: "/input" + (str(i) if i else "") for i, key in enumerate(binding["files"])}
    for key, value in params.items():
        if key in binding["flags"]:
            values["$" + key] = binding["flags"][key] if value else None
        elif key not in binding["files"]:
            values["$" + key] = scalar(value)
    output = binding["output"]
    if output:
        values["$output"] = "/out/" + output["name"]
    args = [arg for x in binding["args"] if (arg := values.get(x, x)) is not None]
    folder = files.root / "output" / uuid.uuid4().hex
    folder.mkdir()
    text = run(program, args, folder, sources)
    if not output:
        if any(folder.iterdir()):
            raise ValueError("出现意外文件")
        return {"text": text.strip()}
    path = folder / output["name"]
    if (list(folder.iterdir()) != [path] or path.is_symlink() or not path.is_file()
            or not path.stat().st_size or mime(path) != output["mime"]):
        raise ValueError("缺少有效的唯一产物")
    return files.register(path, path.name, output["mime"])
