"""Validate platform data against the local execution policy."""
import math
import re

from jsonschema import Draft202012Validator, SchemaError

from provider import FLAG, NAME

IDENT = re.compile(r"[A-Za-z][A-Za-z0-9_]{0,63}")
MIME = re.compile(r"[a-zA-Z0-9.+-]+/[a-zA-Z0-9.+-]+")
SAFE_TEXT = r"^[^\s@/\\-][^/\\\x00-\x1f\x7f]*$"


def closed(spec):
    fields = spec["properties"]
    if (set(spec) != {"type", "properties", "required", "additionalProperties"}
            or spec["type"] != "object" or spec["additionalProperties"] is not False
            or sorted(spec["required"]) != sorted(fields)):
        raise ValueError("参数必须全部声明且必填")
    return fields


def validate_file(field):
    props = closed(field)
    location = closed(props["location"])
    content = props["contentType"]
    if (location != {"type": {"const": "node"}, "peerId": {"const": "local"}}
            or set(props) != {"id", "name", "size", "contentType", "location"}
            or props["id"] != {"type": "string", "pattern": "^[0-9a-f]{32}$"}
            or props["name"] != {"type": "string"}
            or props["size"] != {"type": "integer", "minimum": 0}
            or content["type"] != "string" or set(content) - {"type", "const", "pattern"}
            or "const" in content and not MIME.fullmatch(content["const"])
            or "pattern" in content and not re.fullmatch(r"\^(?:[a-zA-Z0-9-]|\[[.+]\])+/", content["pattern"])):
        raise ValueError("文件引用无效")


def validate_tool(tool, binding, options):
    if (set(tool) != {"name", "description", "inputSchema"}
            or not IDENT.fullmatch(tool["name"]) or tool["name"] == "import_file"
            or not isinstance(tool["description"], str) or not tool["description"].strip()):
        raise ValueError("工具名称或描述无效")
    fields = closed(tool["inputSchema"])
    files, flags = binding["files"], binding["flags"]
    if (set(binding) != {"files", "flags", "args", "output"}
            or sorted(files) != sorted(k for k, v in fields.items() if v["type"] == "object")
            or set(flags) != {k for k, v in fields.items() if v["type"] == "boolean"}
            or not set(flags.values()) <= options):
        raise ValueError("绑定与输入字段不匹配")
    for key, field in fields.items():
        if not IDENT.fullmatch(key) or key == "output":
            raise ValueError("参数名无效")
        kind = field["type"]
        extra = set(field) - {"type", "description"}
        if key in files:
            validate_file(field)
        elif kind in ("integer", "number"):
            if extra - {"minimum", "maximum"} or field.get("minimum", -math.inf) > field.get("maximum", math.inf):
                raise ValueError("数值约束无效")
        elif kind == "string" and extra == {"enum"}:
            if not field["enum"] or not all(NAME.fullmatch(x) for x in field["enum"]):
                raise ValueError("枚举无效")
        elif kind == "string":
            if (extra != {"minLength", "maxLength", "pattern"} or field["pattern"] != SAFE_TEXT
                    or field["minLength"] != 1 or field["maxLength"] != 512):
                raise ValueError("文本约束无效")
        elif kind != "boolean" or extra:
            raise ValueError("不支持的字段")
    Draft202012Validator.check_schema(tool["inputSchema"])
    output = binding["output"]
    if output is not None and (set(output) != {"name", "mime"} or not MIME.fullmatch(output["mime"])
                               or not NAME.fullmatch(output["name"]) or output["name"] == "ref.json"):
        raise ValueError("输出文件无效")
    args = binding["args"]
    expected = ["$" + key for key in fields] + (["$output"] if output else [])
    if not isinstance(args, list) or sorted(x for x in args if x.startswith("$")) != sorted(expected):
        raise ValueError("参数引用不匹配")
    for arg in args:
        if arg not in expected and arg not in options and not all(NAME.fullmatch(x) for x in arg.split(",")):
            raise ValueError("无依据的选项或不安全的常量")


def check(candidate, report, occupied=()):
    if (candidate.get("format") != 2 or any(candidate[k] != report[k] for k in ("program", "version"))
            or not isinstance(candidate["tools"], list)):
        raise ValueError("平台响应与程序不匹配")
    options = {x for x in candidate["options"] if FLAG.fullmatch(x)}
    if "help" in report:
        options &= {flag for page in report["help"] for flag in
                    re.findall(r"(?<!\w)--?[a-zA-Z][\w-]*", page["text"])}
    tools, bindings = [], {}
    rejected = list(candidate["rejected"])
    for tool in candidate["tools"]:
        try:
            name = tool["name"]
            if name in bindings or name in occupied:
                raise ValueError("工具重名")
            binding = candidate["bindings"][name]
            validate_tool(tool, binding, options)
        except (ValueError, TypeError, KeyError, AttributeError, SchemaError) as error:
            rejected.append(f"{tool.get('name', '?') if isinstance(tool, dict) else '?'}: {str(error)[:100]}")
            continue
        tools.append(tool)
        bindings[name] = binding
    if not tools:
        raise ValueError("没有可发布工具 " + "; ".join(rejected[:3]))
    return dict(candidate, tools=tools, bindings=bindings, rejected=rejected, options=sorted(options))


def scalar(value):
    if type(value) in (int, float) and math.isfinite(value):
        return str(value)
    if isinstance(value, str) and re.fullmatch(SAFE_TEXT, value) and not re.search(r"[\x00-\x1f\x7f]", value):
        return value
    raise ValueError("输入参数无效")
