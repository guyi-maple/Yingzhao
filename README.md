# Yingzhao V0.2

在 TOML 文件中选择要暴露的 CLI。客户端先按名称和版本向平台查询 MCP 定义。首次遇到该版本时，客户端才采集帮助，云平台调用大模型生成工具，校验后写入 PostgreSQL。其他客户端可以复用同一份定义。客户端逐项校验定义后发布，调用时才在隔离环境执行。

[设计方案](docs/platform-design.md) · [任务清单](docs/tasks.md)

## 启动云平台

使用 JDK 21、Maven、Spring Boot 4.2.1、Spring Data JPA 和 PostgreSQL。可在仓库根目录通过 [Compose](compose.yaml) 启动本地开发数据库。

```sh
docker compose up -d --wait
```

PostgreSQL 17 仅监听 `127.0.0.1:5432`，数据库为 `yingzhao`。开发环境的默认用户名和密码均为 `root`，与平台配置一致。若要自定义，请在首次启动前设置 `SPRING_DATASOURCE_USERNAME` 和 `SPRING_DATASOURCE_PASSWORD`，并在相同环境下启动 Java 服务。更改环境变量不会修改已有数据卷中的账号。使用 `docker compose down` 停止服务并保留数据。

已有数据库可跳过 Compose，直接设置 `SPRING_DATASOURCE_URL` 和上述账号变量。仅在平台进程的环境中配置以下变量，客户端无需模型凭证。

| 变量 | 用途 |
| --- | --- |
| `YINGZHAO_MODEL_URL` | Chat Completions 接口地址。根地址和 /v1 基础地址自动追加 /chat/completions，完整地址原样使用 |
| `YINGZHAO_MODEL` | 服务支持的模型名 |
| `YINGZHAO_MODEL_KEY` | 可选的 Bearer 密钥 |

确认 PostgreSQL 已就绪后运行以下命令。

```sh
mvn clean package
java -jar target/yingzhao-0.2.0.jar
```

默认监听 `127.0.0.1:8787`。V0.2 限可信团队使用。需要跨主机访问时应通过受控网络提供服务。平台自动创建 `cli_definition` 表，保留旧 `cli_rule` 表但不再读取它。没有模型配置时仍可读取已缓存定义，新生成请求返回 503。

## 同步客户端

在另一终端使用 Python 3.11+，Linux 系统需提供 `bwrap`、`prlimit`、`file` 及用户和网络命名空间。仅选择可信原生程序和可信平台。

编辑 [client/yingzhao.toml](client/yingzhao.toml)，程序可以用名称或绝对路径指定。

```toml
platform = "http://127.0.0.1:8787"
programs = ["wc", "/usr/bin/ffmpeg"]
```

```sh
python3 -m venv .venv
.venv/bin/python -m pip install -r client/requirements.txt
.venv/bin/python client/yingzhao.py sync
```

可在 `sync` 或 `serve` 前传 `--config /path/to/client.toml --root /path/to/workdir`。两种模式使用同一份配置。移除程序后重启服务即停止暴露该程序。空列表只提供本地文件导入。

1. 客户端请求 `POST /tools/lookup`，仅提交 `program` 和 `version`。命中时输出 `cache_hit: True` 和零条采集记录。
2. 未命中时，客户端用 `--help`、`-h`、`help` 递归采集帮助，并从根帮助识别扩展主题。每采集 100 页打印一次进度。程序需能在最小 Linux 沙箱中运行。
3. 客户端将脱敏后的帮助一次提交到 `POST /tools/generate`。短帮助只调用一次模型。长帮助先由代码提取根帮助、命令目录和选项，调用一次模型发现能力。再按关键词检索原文，每批生成最多 4 项工具，服务端最多并发 3 次模型请求。假设发现 13 项能力，共调用模型 5 次。目录压缩可能遗漏冷门能力。平台不持久化帮助正文，用户文件留在客户端。
4. 平台将候选逐项展开为 MCP Schema 和参数绑定。客户端独立校验，返回 `tools` 和被拒绝的 `rejected`。诊断见 `.yingzhao/work/<程序名>/`，其中包含本地原始帮助，请勿公开。

等待生成时，客户端每 5 秒向 `POST /tools/progress` 查询阶段，并在终端显示等待时间。以下为示例。

```text
example 发现能力，帮助 800 页，提交 18520 字符，已等待 5 秒
example 发现 13 项能力，生成批次 2/4，有效工具 8，失败批次 0，已等待 15 秒
example 云端生成完成，耗时 23 秒
```

进度仅存于处理该请求的服务实例，生成结束后清除。若只看到等待时间，可查看该实例的日志。查询进度失败不会重新生成。90 秒超时作用于单次模型调用，整个同步可能更长。

若自动探测无法识别某个程序的主题，可在客户端 TOML 末尾为该程序配置帮助查询。下例中 `example` 必须与配置中的程序名一致。配置会替代自动探测，`topics` 中的空串表示根帮助。列表第一行是标题，`column` 从 0 开始，可选 0、1 或 "auto"。

```toml
[profiles.example]
prefix = []
help = "--help"
separator = "="
topics = ["", "full"]
lists = { module = { flag = "--modules", column = 0 } }
```

## 重新生成

升级后先重启新版平台。旧格式的云端定义在普通同步时自动重建，旧格式的本地清单需要重新同步。已使用格式 2 的定义可以按需刷新。

```sh
# 仅重新生成已配置的 ffmpeg
.venv/bin/python client/yingzhao.py sync --regenerate ffmpeg
# 重新生成配置中的全部程序
.venv/bin/python client/yingzhao.py sync --regenerate
```

强制同步会重新采集帮助并调用云端模型。只要有一个合法工具，新清单就会整体替换该名称和版本的旧清单。部分批次失败时仍发布成功的工具，请检查 `rejected`，旧清单中的工具可能减少。发现失败、全部批次失败或全部候选无效时保留旧数据。客户端仅在本机校验通过后替换对应的 `.yingzhao/verified/programs/` 文件。其他设备下次普通同步时获取新定义。已经运行的 MCP 服务需要重启。

## 离线 MCP 调用

同步成功后可以关闭平台。在 MCP 客户端中将下列命令配置为 stdio 服务。若工作目录不同，请使用绝对路径。

```sh
.venv/bin/python client/yingzhao.py --root .yingzhao serve
```

用 `tools/list` 获取实际工具名与参数。把文件放入工作目录的 `input/`，调用 `import_file` 并传入文件名，得到 FileRef。文件字段传入 FileRef，可同时引用多个文件。工具返回标准输出文本或新的 FileRef，产物保存在 `output/<结果 id>/` 下。命令运行在禁网沙箱中，单次限时 30 秒，单文件上限 32 MiB。

模型可以声明字符串、整数、数值、布尔开关、枚举和文件参数。详见[工具生成提示](src/main/resources/generate.txt)。同步通过只表示契约合法，模型生成的工具数量和实际效果取决于帮助内容、模型及本机程序构建。请先用测试文件试用。

## 集成测试

使用独立的空白测试库，设置上述数据库环境变量，先打包 Java 平台。请确保已安装 GNU Coreutils 和 FFmpeg。

```sh
.venv/bin/python -m pip install -r client/tests/requirements.txt
PYTHONPATH=client .venv/bin/python -m unittest discover -s client/tests -v
```

测试使用真实 Java 平台、PostgreSQL、Bubblewrap 和 MCP 客户端。模型接口由本地 HTTP 测试替身提供，测试不消耗外部模型额度。

## V0.2 固定样本评测

[评测报告](docs/evaluation-v0.2.md) · [预期命令、工具与用例](client/tests/evaluate.py)

在完成上述构建和测试依赖安装后，确认可执行 `ffmpeg`、`ffprobe` 和 `kubectl`。评测会重新生成两款 CLI 的工具定义。**请使用独立测试库**，避免替换日常使用的同版本缓存。默认启动临时 Java 服务和模拟模型。以下命令假设已创建空库 `yingzhao_eval`，账号变量与启动平台时一致。

```sh
SPRING_DATASOURCE_URL=jdbc:postgresql://127.0.0.1:5432/yingzhao_eval \
  PYTHONPATH=client .venv/bin/python client/tests/evaluate.py > target/evaluation.json
```

终端显示采集和生成进度，JSON 记录各程序的样本数、通过率、漏采、误匹配、调用失败和跳过原因。任一指标未全部通过或有用例跳过时进程返回非零。评测使用临时客户端目录和无凭证样例，不读取本机集群配置。

如需对接真实模型，可在上述命令的脚本名后添加 `--test-platform http://127.0.0.1:8788`，地址换为已启动的独立测试平台。该模式会向指定平台上报脱敏帮助并强制重建定义，产生模型调用费用。评测按固定参数与命令严格匹配，同一用途的其他实现可能被判为不匹配。
