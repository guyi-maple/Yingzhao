# Yingzhao 跨设备服务调度设计

## 1. 业务全景

Yingzhao 让一台设备上的应用使用其他设备提供的 MCP 工具和 Agent。每台设备运行一个 Go 节点，可以同时消费和提供服务。使用者只需接入本机节点，服务提供者继续维护自己原有的 MCP Server 或 Agent。

用两台设备说明整个系统的工作方式。

- **设备 A** 有外部助手、本地视频和 Codex。
- **设备 B** 有提供 trim、probe 工具的 FFmpeg MCP Server，还有一个需要访问 Codex 的编辑器。
- **云端** 维护服务目录和连接信息，帮助调用方按需求找到服务。

| 业务 | 发起方 | 成功时得到什么 | 关键技术 |
| --- | --- | --- | --- |
| [发布服务](#publish) | B 的设备所有者 | 可检索的服务地址和工具清单 | Go、MCP Client、注册租约 |
| [按需求找工具](#discover) | A 的助手 | 候选工具、参数约束和来源 | MCP Gateway、Spring AI、pgvector |
| [跨设备调用工具](#invoke) | A 的助手 | B 上某个工具的执行结果 | MCP 聚合路由、libp2p Stream |
| [跨设备处理文件](#files) | A 的用户 | 在 A 可打开的剪辑成品 | 反向开流、按需下载、内容缓存 |
| [远程使用 Agent](#agent) | B 的应用或编辑器 | A 上 Codex 的连续多轮回答 | HTTP、SSE、ACP、会话映射 |

### 一次剪辑请求的完整路径

用户在 A 选择 demo.mp4，要求「截取前 10 秒并保存到本机」。图中 B 已发布服务。助手决定调用哪个工具，网关负责执行这项决定。

```mermaid
sequenceDiagram
    actor U as 用户
    participant X as A 的助手
    participant A as A 的网关
    participant C as 云端目录
    participant B as B 的节点
    participant M as B 的 FFmpeg MCP
    U->>X: 选择视频，要求截取前 10 秒
    X->>A: search_services("截取视频片段")
    A->>C: 查询视频处理能力
    C-->>A: B 的 video 服务、trim 和参数定义
    A-->>X: 返回候选
    X->>A: call_tool(目标服务, trim, 参数)
    A->>C: 解析服务地址
    C-->>A: B 的 PeerID 和候选网络地址
    A->>B: 打开工具流，发送调用和文件 URI
    B->>A: 反向打开文件流，请求输入
    A-->>B: 返回元数据，缓存未命中时发送视频
    B->>M: tools/call，使用 B 的本地路径
    M-->>B: 返回成品路径
    B-->>A: 工具流返回成品 URI
    A-->>X: 返回剪辑结果
    X->>A: fetch_file(成品 URI)
    A->>B: 拉取成品
    B-->>A: 成品字节
    A-->>X: 已保存到 A 的导出目录
    X-->>U: 返回本机文件位置
```

云端参与搜索和地址解析。工具参数、视频和对话通过设备之间的连接传输。若需要中继，单独的 libp2p Relay 转发流量。云端目录不接收视频或执行剪辑。使用外部模型时，搜索文本或对话仍会发送给对应模型提供方。

### 三种地址分别解决什么问题

| 标识 | 示例 | 生命周期 |
| --- | --- | --- |
| 业务 URI | `yingzhao://device-b.video.mcp` | 服务名和设备名不变，URI 就不变。trim 是工具名，单独传递 |
| PeerID | B 的节点公钥所对应的身份 | Go 节点持久化私钥，重启后继续使用 |
| multiaddr | `/ip4/192.168.1.22/tcp/4102` | 网络、端口或中继变化时更新，一台设备可以有多个 |

一个 URI 定位一个服务，多个服务可以解析到同一个 PeerID。一条设备连接又可以同时承载多个工具、文件和会话请求。libp2p 在这里提供应用间通信，业务程序无需虚拟网卡。

<a id="publish"></a>
## 2. 发布服务：让 B 上的工具出现在 A 的搜索结果中

**触发条件**是节点启动、服务配置变化，或者本地 MCP Server 的工具列表变化。设备所有者配置要公开的服务、接入方式和允许的工具。以 video 为例，B 只公开 probe 和 trim，其余工具即使能从本机调用，也不进入目录。

```mermaid
sequenceDiagram
    participant B as B 的 Go 节点
    participant M as 本地 MCP Server
    participant C as Java 控制面
    participant I as 搜索索引
    B->>B: 加载设备密钥，启动 libp2p Host
    B->>M: initialize，协商能力和版本
    M-->>B: 声明 tools 能力
    B->>M: notifications/initialized
    B->>M: tools/list，遍历分页
    M-->>B: 工具名、描述、输入输出 schema
    B->>B: 过滤允许的工具，建立本地路由
    B->>C: PUT /v1/devices/device-b，提交完整快照
    C->>C: 绑定设备身份，生成服务 URI，事务更新目录
    C-->>B: 服务 URI、租约和候选中继
    C->>I: 异步更新有变化的工具文档
    loop 租约有效期间
        B->>C: 续约或提交更新后的快照
    end
```

### Go 节点如何聚合多个 MCP Server

B 对每个上游服务充当 **MCP Client**。对于 stdio 服务，B 用 `os/exec` 启动配置好的子进程，通过标准输入输出建立 MCP 会话。对于已运行的 Streamable HTTP 服务，B 用 MCP SDK 连接其端点。两种方式最终都得到可列举、可调用工具的客户端会话。

B 维护一张本地路由表。假设另一台本地 MCP Server 也提供 probe，聚合后仍保留两个独立入口。

| 服务 URI | 对外工具名 | 本地会话 | 实际调用 |
| --- | --- | --- | --- |
| `yingzhao://device-b.video.mcp` | probe | video 的 stdio 会话 | probe |
| `yingzhao://device-b.video.mcp` | trim | video 的 stdio 会话 | trim |
| `yingzhao://device-b.audio.mcp` | probe | audio 的 HTTP 会话 | probe |

路由键是 **服务 URI 与工具名的组合**。云端保存可公开的描述、参数定义、文件字段和版本。启动命令、环境变量、真实端点、客户端连接都留在 B。Agent 按配置登记为 `yingzhao://device-a.codex.agent`，公开说明和会话能力，不走 MCP 工具枚举。

### 服务发生变化时

上游支持列表变化通知时，B 收到 `notifications/tools/list_changed` 后重新拉取完整清单。否则定期刷新。Go 节点先构建新路由表，再一次性切换，正在执行的请求持有原会话直至结束。上游退出时立即停止接收该服务的新调用，并上报剩余清单。

云端用 Java 21、Spring Boot 4.2.1、JPA 和 PostgreSQL 管理设备、服务、工具三层数据。每次注册返回一个租约，建议 20 秒续约、60 秒过期。旧租约不能覆盖新注册。设备失联后搜索和解析同时排除该设备。目录快照提交后即可按关键词查找，向量更新不阻塞上线。

<a id="discover"></a>
## 3. 搜索服务：助手如何从一个 MCP 入口找到全网工具

A 的外部助手只连接本机网关的 `/mcp`。A 在这里充当 **MCP Server**。助手初始化后执行标准 `tools/list`，看到三个固定工具。

| 网关工具 | 参数 | 职责 |
| --- | --- | --- |
| `search_services` | query、kind、limit | 按需求找 MCP 工具或 Agent |
| `call_tool` | target、tool、arguments、schemaVersion | 执行一个明确选定的 MCP 工具 |
| `fetch_file` | uri | 将远端成品保存到本机配置的导出目录 |

**聚合策略采用按需发现。** 全网可能有数百个工具，而且不同 MCP Server 经常有同名工具。如果全部展开为 A 的 tools/list，助手每次连接都要接收完整清单，设备上下线也会影响所有客户端。固定入口把候选范围缩小到当前任务。代价是助手需要多做一次搜索，且通用 call_tool 的 arguments 只能声明为对象，具体字段约束由搜索结果提供，调用时由网关再次校验。

### 从一句话到一份可调用的工具描述

1. 助手通过 MCP 的 `tools/call` 调用 search_services。A 将「截取视频开头十秒」和 kind=mcp 发送到云端 `POST /v1/search`。这里的搜索是 Yingzhao 提供的业务工具。
2. 注册时，云端已把每个工具的用途、输入和输出说明组织成一份文档。Agent 每个服务一份。Spring AI 的 EmbeddingModel 将文档转换成向量，pgvector 保存向量及对应的目录键。内容或模型版本变化才重新计算。
3. 查询时用同一模型编码问题，先限定在线设备和服务类型，再按余弦距离取前 10 项。聊天模型比较候选的用途和参数，例如排除只能读取视频信息的 probe。允许没有合适结果。
4. 云端只接受模型返回的候选键，从目录补齐真实 URI 和 schema。A 将结果作为 MCP 工具结果交还助手。助手根据参数定义组装下一次调用，缺少必要输入时向用户询问。

下面是返回给助手的一条候选，省略 MCP 外层消息。

```json
{
  "target": "yingzhao://device-b.video.mcp",
  "tool": "trim",
  "description": "从指定起点截取一段视频，返回成品文件 URI",
  "schemaVersion": "v3",
  "inputSchema": {
    "type": "object",
    "properties": {
      "input": {"type": "string", "description": "已获准读取的 Yingzhao 文件 URI"},
      "startSec": {"type": "number", "minimum": 0},
      "durationSec": {"type": "number", "exclusiveMinimum": 0}
    },
    "required": ["input", "startSec", "durationSec"]
  }
}
```

向量模型故障时回退到关键词查询。聊天模型不可用时返回标注为未复核的召回结果。搜索只提供建议，不自动执行。若 kind=agent，返回 Agent URI 和能力说明，交给第 6 节的会话入口使用。

<a id="invoke"></a>
## 4. 调用工具：一次 MCP 请求怎样到达另一台设备

先看不涉及文件的例子。A 的助手要调用 B 的 demo 服务回显一段文字。助手发给本机网关的标准 MCP 请求如下。

```json
{
  "jsonrpc": "2.0", "id": 17, "method": "tools/call",
  "params": {
    "name": "call_tool",
    "arguments": {
      "target": "yingzhao://device-b.demo.mcp",
      "tool": "echo", "schemaVersion": "v1",
      "arguments": {"text": "你好"}
    }
  }
}
```

### 4.1 聚合网关在哪里转换请求

```mermaid
sequenceDiagram
    participant X as 外部 MCP Client
    participant A as A 的 Gateway
    participant C as 云端目录
    participant B as B 的 Go 节点
    participant M as demo MCP Server
    X->>A: tools/call，调用 call_tool，ID 17
    A->>C: GET /v1/resolve，携带目标 URI
    C-->>A: PeerID、地址、有效期、工具版本
    A->>B: 工具流 r1，调用 demo.echo
    B->>B: 检查对端、目标、工具版本和参数
    B->>M: tools/call，调用 echo，ID 8
    M-->>B: ID 8，返回 CallToolResult
    B-->>A: r1，返回 CallToolResult
    A-->>X: ID 17，返回 CallToolResult
```

A 终止外部 MCP 会话，取出 call_tool 的参数，分配内部调用 ID r1。B 用目标 URI 和工具名定位具体会话，通过 SDK 发出新的 MCP 请求。此时工具名是 echo，参数只有 `{"text":"你好"}`。两个 MCP 会话的 JSON-RPC ID 独立管理，r1 用于跨设备追踪。

返回时保留 content、structuredContent 和 isError。若 B 的工具版本已经变化，返回 `SCHEMA_CHANGED`，让助手重新搜索。若目标在 A 本机，直接调用同一个本地分发器，跳过远端拨号。首期聚合范围是工具调用，MCP 的资源订阅、提示模板和反向交互能力暂不代理。

### 4.2 libp2p 如何把请求送到 B

Go 节点持有一个长期运行的 **Host**，负责身份、监听和连接管理。**Connection** 是两个 Peer 之间的连接。**Stream** 是连接中一条独立的双向字节流。可以把它类比成 HTTP/2 在同一连接上并发处理多个请求，但这里每条流的消息格式和生命周期由 Yingzhao 定义。

```mermaid
flowchart TD
    P["取得目标 PeerID 和候选地址"] --> Q{"已有可用连接？"}
    Q -->|有| S["NewStream 协商业务协议"]
    Q -->|无| D["Host.Connect 尝试直连"]
    D -->|成功| S
    D -->|失败| R{"B 发布了有效中继地址？"}
    R -->|有| T["通过 Relay 连接 B"]
    R -->|无| E["返回设备不可达"]
    T -->|成功| S
    T -->|失败| E
    S --> H["B 的 SetStreamHandler 处理请求"]
    H --> F["返回结果并关闭本次流，保留连接"]
```

B 位于 NAT 后时，先主动连接双方可达的中继 R，申请 Circuit Relay v2 预约。预约成功后将中继路径补充上报给云端。A 拿到的完整拨号地址形如 `/ip4/<R地址>/tcp/4001/p2p/<R身份>/p2p-circuit/p2p/<B身份>`。R 根据预约把连接转到 B。两端可以继续尝试打洞，成功后新请求优先走直连。中继有流量和时长限制，传大文件前应检查是否满足要求。详见 [libp2p 跨网连接流程](https://docs.libp2p.io/concepts/hole-punching)。

### 4.3 Go 节点怎样区分三类流量

| 协议 ID | 发起方 | 一条流的生命周期 |
| --- | --- | --- |
| `/yingzhao/tool/1.0.0` | 工具调用方 | 一帧调用请求，一帧结果或错误 |
| `/yingzhao/file/1.0.0` | 需要文件的一方 | 一帧请求，一帧元数据，下载时随后传指定长度的原始字节 |
| `/yingzhao/agent/1.0.0` | 会话客户端 | 每个操作一条流，提问可连续返回多帧事件 |

流只保证字节顺序。控制消息统一用 4 字节大端长度加 JSON 正文，接收方用 `io.ReadFull` 读满，先校验长度再分配内存。每个协议在 Host 上注册独立处理函数。Go 用 goroutine 并发处理流，用 `context.Context` 传播调用期限和取消。已建立的流要配合 deadline 或 Reset 才能解除阻塞读写。

连接建立失败可以换地址重试。请求已发出却断线时，B 可能已完成写操作，A 应报告「执行结果未知」，不能自动重放。

<a id="files"></a>
## 5. 处理文件：视频在 A，FFmpeg 在 B

本节展开第 1 节中工具流等待结果的那段时间。原有 FFmpeg MCP Server 只认识本机路径，文件传输和路径转换都由节点完成。

### 5.1 同一份输入在三处的表示

| 位置 | input 的值 | 谁能解释这个值 |
| --- | --- | --- |
| A 上用户选择的源文件 | `/Users/alice/Movies/demo.mp4` | A 的文件模块 |
| 助手提交给 call_tool 的参数 | `yingzhao://device-a.file/exports/demo.mp4` | A 按逻辑根 exports 查找源文件 |
| B 真正传给 trim 的参数 | `/work/jobs/j42/input.mp4` | B 上的 FFmpeg MCP Server |

A 的使用者预先将 Movies 配为逻辑导出根 exports。本地文件选择器或调用应用将用户选定的文件转换成 URI，并在 A 记录授权。只提供纯 MCP 接口时，用户需提供已在 A 登记的文件 URI。B 的服务配置声明输入字段 `/input` 和结构化结果字段 `/output` 为文件字段。发布时 B 将这些字段的本地路径要求转换成对外的 URI 要求，普通文本里的 URI 不会触发传输。

助手提交给 call_tool 的业务参数如下。

```json
{
  "target": "yingzhao://device-b.video.mcp",
  "tool": "trim",
  "schemaVersion": "v3",
  "arguments": {
    "input": "yingzhao://device-a.file/exports/demo.mp4",
    "startSec": 0,
    "durationSec": 10
  }
}
```

### 5.2 B 拉取输入，A 拉取输出

```mermaid
sequenceDiagram
    participant A as A 的节点
    participant B as B 的节点
    participant F as B 的文件缓存
    participant M as FFmpeg MCP
    A->>B: 工具流 r2，trim(input URI, 0, 10)
    B->>A: 文件流 stat(r2, input URI)
    A-->>B: size 和 sha256
    B->>F: 按摘要查询
    alt 缓存可用
        F-->>B: 已验证的缓存文件
    else 缓存缺失
        B->>A: 文件流 get(r2, input URI, 预期摘要)
        A-->>B: 文件头和原始字节
        B->>F: 写临时文件，校验后提交
    end
    B->>M: trim(任务目录内的路径, 0, 10)
    M-->>B: 成品的本地路径
    B->>B: 登记成品并生成文件 URI
    B-->>A: r2 返回成品 URI
    opt 用户要求保存到 A
        A->>B: fetch_file 触发反向下载成品
        B-->>A: 元数据和成品字节
        A->>A: 校验并保存，返回本机位置
    end
```

**为什么由 B 拉取？** B 知道本地有哪些缓存，也知道工具何时需要文件。A 可以先发送很小的调用请求。B 只有在缺少对应内容时才下载。成品也采用同样的规则，若用户只需要成品 URI，就不必立即传回视频。

**为什么不会互相等待？** A 等待 r2 响应时，Host 依然能接收 B 发起的新流。B 在同一条连接上主动 NewStream，A 的文件处理函数独立响应。工具流和文件流不能共用一把贯穿整次调用的锁。B 无需另行访问 A 的 HTTP 端口。

**如何保证文件可用？** A 每次先核对调用方、文件和有效期。B 用摘要区分同名不同内容，用 `io.CopyN` 边写临时文件边计算摘要。校验通过后原子重命名，同一摘要的并发下载只执行一次。任务使用独立的只读输入副本，避免工具修改缓存。中断时清理半成品，校验失败不执行 trim。

**如何限定访问范围？** 输入授权绑定 r2、B 的 PeerID 和文件 URI。B 从连接核对输入提供者确实为 A。成品绑定 A 的 PeerID 和有期限的 URI，例如 `yingzhao://device-b.file/exports/j42/clip.mp4`。节点只能在配置的导出根内打开文件，拒绝路径和符号链接越界。B 只返回已映射的成品引用，过滤包含本地路径的文本。成品下载失败时，在有效期内单独重试下载即可，无需再次剪辑。

<a id="agent"></a>
## 6. 远程使用 Agent：在 B 上访问 A 的 Codex

现在交换设备角色。B 上的程序希望向 A 的 Codex 提问，后续还要基于上一轮回答追问。工具调用通常一次请求就结束，Agent 则需要保存多轮上下文，并允许一轮产生多次更新。

**两种入口使用同一套会话逻辑。** B 的应用直接访问本机 HTTP 服务。编辑器启动 B 上的 ACP 适配进程，适配进程把 ACP 请求转换成本机 HTTP 调用。两种入口各自创建会话，默认不共享聊天记录。

```mermaid
sequenceDiagram
    participant X as B 的应用或 ACP 适配器
    participant B as B 的会话服务
    participant C as 云端目录
    participant A as A 的 Agent 适配器
    participant Z as Codex App Server
    X->>B: 创建会话，指定 device-a.codex.agent
    B->>C: 解析 Agent URI
    C-->>B: A 的 PeerID 和地址
    B->>A: open
    A->>Z: thread/start
    Z-->>A: threadId
    A-->>B: 远端会话 sA
    B-->>X: 本机会话 sB
    loop 同一会话多轮提问
        X->>B: 向 sB 提问
        B->>A: prompt(sA, turnId, text)
        A->>Z: turn/start，复用 threadId
        loop 生成回答
            Z-->>A: 文本增量
            A-->>B: delta
            B-->>X: 流式转发或暂存
        end
        Z-->>A: turn/completed
        A-->>B: done 或 error
        B-->>X: 完整回答或流结束
    end
```

### 6.1 应用通过 HTTP 提问

B 的应用调用 `POST /v1/sessions`，提交 `{"target":"yingzhao://device-a.codex.agent"}`，得到 sB。随后向 `POST /v1/sessions/sB/turns` 提交 `{"text":"请解释这个项目的模块关系"}`。

| 应用场景 | B 如何处理同一批来自 A 的事件 |
| --- | --- |
| 后台程序需要完整答案 | 默认阻塞，按顺序拼接 delta，收到 done 后一次返回 text、turnId 和 stopReason |
| 聊天界面需要逐段显示 | 请求头带 `Accept: text/event-stream`，B 用 SSE 逐条发送并 Flush，最后发送 done 或 error |
| 用户点击停止 | B 接收 `POST /v1/sessions/sB/turns/{turnId}/cancel`，另开一条流向 A 发 cancel，原回答流返回取消状态 |
| 用户结束对话 | `DELETE /v1/sessions/sB` 触发远端 close，释放映射和本地资源 |

SSE 只用于 B 与本机应用之间。A 到 B 始终使用 Agent 流。阻塞模式和流式模式仅在 B 的输出方式上有区别。

### 6.2 编辑器通过 ACP 使用远端 Agent

编辑器启动 `yingzhao acp --target yingzhao://device-a.codex.agent`。对编辑器而言，这个进程就是它连接的 Agent。进程使用标准输入输出交换 ACP 消息，日志写 stderr，复用 B 常驻节点的网络连接。

| ACP 消息 | B 的转换动作 |
| --- | --- |
| `initialize` | 协商版本，只声明可提供的能力 |
| `session/new` | 调用本机创建会话接口，将 ACP 会话 ID 绑定到 sB |
| `session/prompt` | 发起 SSE 请求，把每个 delta 转成 `session/update` 的 agent_message_chunk，收到结束事件后响应原 prompt |
| `session/cancel` | 取消正在运行的一轮，原 prompt 最终返回 cancelled |

首期只代理文本会话。编辑器传入的 B 本地工作目录在 A 上没有天然对应关系。A 只使用预先配置的工作区。若项目只在 B 上，Codex 无法直接读取，需另行设计工作区同步。详见 [ACP 会话建立](https://agentclientprotocol.com/protocol/v1/session-setup)和[单轮交互](https://agentclientprotocol.com/protocol/v1/prompt-turn)。

### 6.3 为什么追问能保留上下文

B 保存 `sB → A 的 PeerID + sA`。A 保存 `B 的 PeerID + sA → Codex threadId`。每次追问新开一条 Agent 流，但 A 继续使用原来的 threadId。网络连接可以更换，对话身份由映射决定。A 侧按 [Codex App Server 协议](https://developers.openai.com/codex/app-server/) 完成初始化，将文本增量转换为 delta，取消映射为 turn/interrupt。

同一会话只允许一轮运行。Go 节点按会话保存当前 turnId 和取消函数，锁只保护状态变更。断线时传播取消，避免后台持续生成。若 A 重启导致会话映射丢失，B 明确返回会话已过期，不能偷偷新建空线程继续回答。

## 7. 一期范围与关键验证

沿用草案，一期暂不实现云端签发访问 token。PeerID 只能确认通信对端的身份。实验环境手工绑定可信设备和 PeerID，服务端在每条入站流核对身份与本地允许列表。MCP 和 HTTP 只监听回环地址，控制面限私有环境，Agent 使用受限工作区，不自动批准高权限操作。

| 验证场景 | 应观察到的业务结果 |
| --- | --- |
| B 同时发布两个名为 probe 的工具 | A 能按服务 URI 分别调用，撤下一项不影响另一项 |
| B 换网络且双方无法直连 | 云端更新路由，A 通过预约中继调用同一 URI，日志可区分直连和中继 |
| 搜索后 B 修改了 trim 的必填参数 | 旧请求被拒绝，助手重新获取参数定义，无错误执行 |
| 连续两次剪辑同一视频，再用同名新文件剪辑 | 第二次复用缓存，第三次重新传输，A 能取回正确成品 |
| B 同时发起两个独立对话，取消其中一个 | 另一会话继续输出，追问上下文不串联 |
| 云端短时不可用 | 已建立的业务流可继续，依赖新搜索或新解析的请求明确失败 |

联调时用同一 requestId 关联 A 的网关、B 的分发器和文件传输。Agent 另记 sessionId 与 turnId。记录阶段耗时、连接路径、缓存命中和传输字节数，即可判断一次慢调用耗在搜索、建连、传文件还是上游执行。
