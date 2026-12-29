# Yingzhao V0.1

指定一个 CLI，客户端递归读取帮助，平台按规则生成 MCP 工具列表。客户端在本地验证后发布工具，整个流程不调用大模型。

[设计方案](docs/platform-design.md) · [开发任务](docs/tasks.md)

## 快速开始

在仓库根目录执行。验证环境为 Ubuntu 24.04、Python 3.12、FFmpeg 6.1.1 与 GNU coreutils 9.4。系统需提供 `bwrap`、`prlimit`、`file`，并允许 Bubblewrap 创建用户和网络命名空间。仅使用可信程序、平台及本人可写的工作目录。

终端一启动平台。平台使用 Python 标准库，默认监听本机 8787 端口。

```sh
python3 server.py
```

终端二安装依赖，分别同步两个 CLI。

```sh
python3 -m venv .venv
.venv/bin/python -m pip install -r client/requirements.txt
.venv/bin/python client/yingzhao.py sync --cli wc
.venv/bin/python client/yingzhao.py sync --cli /usr/bin/ffmpeg
```

`--cli` 支持程序名或路径。先请求 `/tools/profile`，按配置或通用帮助格式采集，再将脱敏后的完整帮助一次提交给 `/tools/generate`。FFmpeg 约需两千次帮助查询，可能需要几分钟。更换端口时使用 `python3 server.py --port 8788`，在同步命令后追加 `--platform http://127.0.0.1:8788`。

- 工作记录位于 `.yingzhao/work/<程序名>/`，包括帮助原文、平台响应与结果。脱敏覆盖常见绝对路径及凭证格式。
- 已验证清单位于 `.yingzhao/verified/programs/<程序名>.json`。每个程序独立替换，失败保留旧版，合法空清单只撤下该程序。旧版单工具清单需重新同步。
- 同步后可关闭平台。工具定义变化时重启 MCP 服务，程序版本变化后重新同步。

## 离线调用

将以下命令配置为 MCP 客户端的 stdio 服务。如果客户端工作目录不同，请改用绝对路径。

```sh
.venv/bin/python client/yingzhao.py --root .yingzhao serve
```

1. 用 `tools/list` 查看已发布工具。将文件放入服务创建的 `.yingzhao/input/`。
2. 调用 `import_file`，传入 `{"name":"demo.mp4"}`，获得文件引用。导入会生成独立副本。
3. 调用 `extract_frame`，参数 `video` 为完整文件引用，`seconds` 为 3。打开 `.yingzhao/output/<结果 id>/frame.png` 查看图片。
4. 导入含三行且末尾有换行的纯文本文件，将引用作为 `count_lines` 的 `file` 参数。标准输出为 `3 /input`，其中 `/input` 是沙箱内的路径。

## 支持范围与扩展

客户端面向 Linux 原生程序，默认尝试 `--help`、`-h` 和 `help`，解析常见英文命令列表。依赖解释器、特殊运行目录或额外资源的 CLI 可能无法在最小沙箱中运行。每次执行限时 30 秒，单个文件上限 32 MiB，无法隔离时停止。

新程序可先尝试通用采集。只有命中平台规则的能力才会暴露给 Agent。当前内置 FFmpeg 截图和 GNU wc 行数统计。在 [rules.py](rules.py) 中添加能力规则，特殊帮助格式可配置枚举查询。绑定支持一个文件输入、数值和枚举参数，输出支持文本或单个文件。平台验证素材 `sample.mkv` 是 6 秒的三色测试视频。

## 自动化测试

```sh
PYTHONPATH=client .venv/bin/python -m unittest discover -s client/tests -v
```

测试覆盖固定帮助样例、临时 HTTP 平台、真实沙箱与离线 MCP。全量帮助采集按快速开始中的两条同步命令验证。
