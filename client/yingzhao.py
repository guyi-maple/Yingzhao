import argparse
import asyncio
import json
import shutil
import sys
from pathlib import Path

from mcp.server.lowlevel import Server
from mcp.server.stdio import stdio_server
from mcp.types import Tool

from executor import execute
from files import Files
from provider import version
from sync import sync


def load(root):
    registry = {}
    for path in sorted((root / "verified/programs").glob("*.json")):
        record = json.loads(path.read_text())
        program = Path(record["path"])
        if not program.is_file() or version(program) != record["version"]:
            print(f"{program.name} 已变化，请重新同步", file=sys.stderr)
            continue
        catalog = record["catalog"]
        for tool in catalog["tools"]:
            name = tool["name"]
            if name in registry:
                raise ValueError(f"工具重名：{name}")
            registry[name] = (program, tool, catalog["bindings"][name])
    return registry


async def serve(root):
    files = Files(root)
    registry = load(root)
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
    commands = parser.add_subparsers(required=True, dest="command")
    update = commands.add_parser("sync")
    update.add_argument("--cli", required=True)
    update.add_argument("--platform", default="http://127.0.0.1:8787")
    commands.add_parser("serve")
    args = parser.parse_args()
    root = args.root.resolve()
    if args.command == "sync":
        binary = shutil.which(args.cli)
        if not binary:
            parser.error("找不到可执行程序")
        print(sync(root, Path(binary).absolute(), args.platform))
    else:
        asyncio.run(serve(root))
