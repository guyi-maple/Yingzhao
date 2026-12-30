import argparse
import asyncio
import json
import shutil
import sys
import tomllib
from pathlib import Path

from mcp.server.lowlevel import Server
from mcp.server.stdio import stdio_server
from mcp.types import Tool

from executor import execute
from files import Files
from provider import version
from sync import sync


def configuration(path):
    config = tomllib.loads(path.read_text())
    entries = config["programs"]
    if not isinstance(entries, list) or not all(isinstance(x, str) and x for x in entries):
        raise ValueError("programs 必须是程序名或路径数组")
    programs = {}
    for entry in entries:
        name = Path(entry).name
        if name in programs:
            raise ValueError(f"重复的程序名：{name}")
        found = shutil.which(entry)
        programs[name] = Path(found).absolute() if found else None
    return config["platform"], programs, config.get("profiles", {})


def load(root, programs):
    registry = {}
    for name, configured in programs.items():
        path = root / "verified/programs" / (name + ".json")
        if not configured or not path.is_file():
            continue
        record = json.loads(path.read_text())
        program = Path(record["path"])
        if configured != program or not program.is_file() or version(program) != record["version"]:
            print(f"{program.name} 已变化，请重新同步", file=sys.stderr)
            continue
        catalog = record["catalog"]
        if catalog.get("format") != 2:
            print(f"{name} 定义格式已变化，请重新同步", file=sys.stderr)
            continue
        for tool in catalog["tools"]:
            name = tool["name"]
            if name in registry:
                raise ValueError(f"工具重名：{name}")
            registry[name] = (program, tool, catalog["bindings"][name])
    return registry


async def serve(root, programs):
    files = Files(root)
    registry = load(root, programs)
    server = Server("yingzhao")
    tools = [Tool(name="import_file", description="从本地 input 目录按文件名导入普通文件",
                  inputSchema={"type": "object", "properties": {"name": {"type": "string"}},
                               "required": ["name"], "additionalProperties": False})]
    tools.extend(Tool(**tool) for _, tool, _ in registry.values())

    @server.list_tools()
    async def list_tools():
        return tools

    @server.call_tool()
    async def call_tool(name, arguments):
        if name == "import_file":
            return await asyncio.to_thread(files.import_file, **arguments)
        if name in registry:
            return await asyncio.to_thread(execute, files, *registry[name], arguments)
        raise ValueError("未发布的工具")

    async with stdio_server() as streams:
        await server.run(*streams, server.create_initialization_options())


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--root", type=Path, default=Path(".yingzhao"))
    parser.add_argument("--config", type=Path, default=Path(__file__).with_suffix(".toml"))
    parser.add_argument("command", choices=["sync", "serve"])
    parser.add_argument("--regenerate", nargs="?", const="*", metavar="PROGRAM",
                        help="重新生成指定程序的定义，省略程序名则全部重新生成")
    args = parser.parse_args()
    root = args.root.resolve()
    platform, programs, profiles = configuration(args.config)
    if args.regenerate is not None and args.command != "sync":
        parser.error("--regenerate 仅支持 sync")
    if args.regenerate not in (None, "*") and args.regenerate not in programs:
        parser.error("程序未在配置中声明")
    if args.command == "sync":
        failed = False
        for name, program in programs.items():
            if args.regenerate not in (None, "*", name):
                continue
            try:
                if not program:
                    raise ValueError("找不到可执行程序")
                print(name, sync(root, program, platform, programs,
                                 regenerate=args.regenerate is not None, profile=profiles.get(name)), flush=True)
            except Exception as exc:
                failed = True
                print(f"{name} 同步失败：{exc}", file=sys.stderr)
        sys.exit(int(failed))
    else:
        asyncio.run(serve(root, programs))
