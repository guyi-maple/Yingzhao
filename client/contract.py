"""Validate platform data against the local execution policy."""
import json
import math
import re

from jsonschema import Draft202012Validator

from provider import FLAG, NAME


def validate_tool(tool, binding, options):
    if (set(tool) != {"name", "description", "inputSchema"}
            or not NAME.fullmatch(tool["name"]) or tool["name"] == "import_file"
            or not isinstance(tool["description"], str) or not tool["description"].strip()):
        raise ValueError("工具名称或描述无效")
    if set(binding) != {"file", "args", "output", "sample", "tests"} or not binding["tests"]:
        raise ValueError("绑定或验收样例缺失")
    spec = tool["inputSchema"]
    if '"$' in json.dumps(spec):
        raise ValueError("只允许内联 Schema")
    Draft202012Validator.check_schema(spec)
    fields = spec.get("properties", {})
    if (set(spec) != {"type", "properties", "required", "additionalProperties"}
            or spec["type"] != "object" or spec["additionalProperties"] is not False
            or set(spec["required"]) != set(fields)):
        raise ValueError("参数必须全部声明且必填")
    file_key = binding["file"]
    if file_key is not None and file_key not in fields:
        raise ValueError("文件参数不存在")
    for key, field in fields.items():
        if not NAME.fullmatch(key) or key == "output":
            raise ValueError("参数名无效")
        if key == file_key:
            props = field["properties"]
            if (set(field) != {"type", "properties", "required", "additionalProperties"}
                    or set(field["required"]) != set(props) or field["additionalProperties"] is not False
                    or set(props) != {"id", "name", "size", "contentType", "location"}):
                raise ValueError("文件引用必须是封闭的本地对象")
            if field["type"] != "object" or not props["contentType"].get("enum"):
                raise ValueError("需要带类型约束的文件引用")
        elif field["type"] in ("integer", "number"):
            if set(field) - {"type", "minimum", "maximum"}:
                raise ValueError("不支持的数值约束")
        elif (set(field) != {"type", "enum"} or field["type"] != "string" or not field.get("enum")
              or not all(NAME.fullmatch(x) for x in field["enum"])):
            raise ValueError("仅支持数值或枚举")
    output = binding["output"]
    if output is not None and (set(output) != {"name", "mime"}
                               or not NAME.fullmatch(output["name"]) or output["name"] == "ref.json"):
        raise ValueError("输出文件名无效")
    args = binding["args"]
    expected = ["$" + key for key in fields] + (["$output"] if output else [])
    if not isinstance(args, list) or sorted(x for x in args if x.startswith("$")) != sorted(expected):
        raise ValueError("参数引用不匹配")
    for arg in args:
        if arg.startswith("$"):
            continue
        if FLAG.fullmatch(arg) and arg in options:
            continue
        if not re.fullmatch(r"[a-zA-Z0-9_]+(?:,[a-zA-Z0-9_]+)*", arg):
            raise ValueError(f"无依据的选项或不安全的常量：{arg}")


def check(candidate, report):
    if (set(candidate) != {"program", "version", "tools", "bindings"}
            or any(candidate[k] != report[k] for k in ("program", "version"))):
        raise ValueError("平台响应与程序不匹配")
    tools, bindings = candidate["tools"], candidate["bindings"]
    if (not isinstance(tools, list) or not isinstance(bindings, dict)
            or len(tools) != len(bindings) or {t["name"] for t in tools} != set(bindings)):
        raise ValueError("工具与绑定不一一对应")
    options = {flag for page in report["help"] for flag in
               re.findall(r"(?<!\w)--?[a-zA-Z][\w-]*", page["text"])}
    for tool in tools:
        validate_tool(tool, bindings[tool["name"]], options)


def scalar(value):
    if type(value) in (int, float) and math.isfinite(value):
        return str(value)
    if isinstance(value, str) and NAME.fullmatch(value):
        return value
    raise ValueError("输入参数无效")
