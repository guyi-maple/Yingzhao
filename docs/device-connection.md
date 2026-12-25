# 设备连接、能力上报与资源下发协议

本文约定 Go 客户端如何将当前能力目录同步给 [Yingzhao 平台](platform-design.md)。平台确认能力上报并向各设备下发已绑定的资源列表。业务调用由本地调用方发起，平台不远程执行操作。

## 1. 连接约定

设备主动建立一条 WebSocket 长连接。平台首版为单实例，每个 clientId 最多有一条有效连接。

| 客户端环境变量 | 约定 |
| --- | --- |
| `PLATFORM_URL` | 平台 WebSocket 基础地址，例如 `wss://platform.example.com`。未配置时仅可发现能力，资源列表为空 |
| `CLIENT_ID` | 接入平台时显式配置的唯一设备标识。使用字母、数字、短横线和下划线，不使用本地默认值 `local` |
| `PLATFORM_TOKEN` | 平台为该 clientId 配置的独立令牌，与本机 gRPC 扩展令牌分开 |

客户端将 `/ws/devices/{clientId}` 追加到基础地址。设备 edge-01 的连接地址为 `wss://platform.example.com/ws/devices/edge-01`。握手请求携带 `Authorization: Bearer <PLATFORM_TOKEN>`。平台从 Spring 配置 `yingzhao.device.tokens` 读取 clientId 与令牌的对应关系，本期不增加凭据管理页面。令牌不进入 URL、能力快照、日志或 CLI 子进程环境。

| 握手结果 | 平台行为 | 客户端行为 |
| --- | --- | --- |
| 101 | 绑定设备标识和连接，记录 connectedAt，显示“等待首次上报” | 立即发送当前完整快照 |
| 401 / 403 | 凭据缺失、无效或与设备不匹配，不登记连接 | 提示检查配置，修正后重启客户端 |
| 409 | 同一标识已有有效连接，保留原连接 | 延时重试，原连接释放前不替换它 |
| 网络异常或平台暂不可用 | 不登记新连接 | 延时重试 |

配置了平台地址但缺少有效设备标识或令牌时，只向 stderr 报告配置错误，继续提供本地 TCP 调用服务。本地能力发现和扩展注册仍可用。启动、未配置平台、认证失败、检测到断线或重连等待首份列表时，可调用资源均为空。客户端不从磁盘恢复上次授权。

## 2. 正常流程

```text
Go 客户端                                      平台
    ── WebSocket 握手 ────────────────────────→ 校验身份与重复连接
    ←─ 101 ─────────────────────────────────── 登记在线，尚未上报
    ── 完整快照（5 项）───────────────────────→ 校验并提交数据库事务
    ←─ accepted ────────────────────────────── 页面显示 5 项
    ←─ resourceList（revision 1）────────────── 按绑定和当前能力筛选
    ── resourceAck（applied）────────────────→ 标记已生效
    ── 扩展注册后的完整快照（6 项）──────────→ 整体替换旧快照
    ←─ accepted ────────────────────────────── 页面显示 6 项
    ←─ resourceList（revision 2）────────────── 重新计算完整列表
    ── resourceAck（applied）────────────────→ 更新下发状态
    ── 关闭连接 ─────────────────────────────→ 移出在线设备列表
```

每次连接成功都从当前能力目录生成快照，包括重连时目录未变的情况。连接期间仅在能力目录变化时重新上报，例如扩展注册、注销或异常断开。普通会话的打开、收发、关闭不触发上报。

## 3. 消息格式

### 客户端发送完整快照

一条 UTF-8 WebSocket 文本消息承载一个[能力上报对象](../client/docs/platform-capability-report.md)。快照与[本地 TCP 调用](../client/docs/client-design.md)中 `capabilities` 的 `result` 内容一致，不附加 JSON-RPC 响应外层或请求编号。以下为合法的空能力快照示例。

```json
{"formatVersion":"1.0","clientId":"edge-01","capabilities":[]}
```

空数组明确清空该设备的能力。客户端断线、尚未完成初始化或生成快照失败时，不得用空数组代替。正常启动时先完成内置能力注册，因此首次上报包含五个内置通道和当时可用的扩展。

### 平台返回处理结果

每条快照对应一条 JSON 文本回复。每条连接最多有一份快照等待回复，因此无需关联编号。等待期间目录再次变化时，客户端只标记需要更新，收到回复后从当前目录生成最新快照。

平台完成校验、提交事务并更新当前连接的展示状态后返回成功。reportedAt 为平台记录的成功上报时间，与页面查询接口一致。

```json
{"status":"accepted","reportedAt":"2026-12-25T09:00:00Z"}
```

拒绝时返回稳定的错误码和说明。说明可包含字段路径，不回显凭据或完整报文。

```json
{"status":"rejected","code":"INVALID_SNAPSHOT","message":"capabilities[0].protocolId 缺失"}
```

| code | 含义 | 客户端处理 |
| --- | --- | --- |
| INVALID_SNAPSHOT | JSON、字段、操作或 Schema 不符合上报格式 | 记录原因，等待目录更新后发送新快照 |
| UNSUPPORTED_VERSION | formatVersion 不是 1.0 | 提示版本不兼容，不重复发送相同快照 |
| CLIENT_ID_MISMATCH | 消息中的 clientId 与握手身份不一致 | 提示检查标识，修正前不重发该快照 |
| SAVE_FAILED | 数据库事务失败 | 保持连接，5 秒后发送当前最新快照 |

### 资源列表格式

平台在同一 WebSocket 上主动发送 UTF-8 JSON 文本消息，每条包含一台设备的**完整有效资源列表**。下例为便于阅读换行，实际作为一条消息发送。能力快照和原有上报回复保持原格式。双方先按 `type` 分派资源消息，不能将下发当作快照回复，或将资源确认当作能力上报。

```json
{
  "type": "resourceList",
  "formatVersion": "1.0",
  "clientId": "edge-01",
  "revision": 1,
  "resources": [
    {
      "resourceId": "111",
      "name": "库存服务健康检查",
      "protocolId": "http",
      "openParams": {"baseUrl": "https://inventory.example.com", "method": "GET", "path": "/health", "allowedParams": []},
      "operations": []
    },
    {
      "resourceId": "inventory",
      "name": "库存查询工具",
      "protocolId": "mcp",
      "openParams": {"url": "https://tools.example.com/mcp", "operation": "callTool", "name": "get_stock", "allowedParams": ["arguments"]},
      "operations": []
    },
    {
      "resourceId": "inventory-tools",
      "name": "库存工具目录",
      "protocolId": "mcp",
      "openParams": {"url": "https://tools.example.com/mcp", "operation": "listTools", "toolNames": ["get_stock"], "allowedParams": []},
      "operations": []
    },
    {
      "resourceId": "test",
      "name": "输出固定文本",
      "protocolId": "cli",
      "openParams": {"argv": ["echo", "123456"]},
      "operations": []
    },
    {
      "resourceId": "db-forward",
      "name": "数据库转发",
      "protocolId": "port-forward",
      "openParams": {"host": "10.0.0.8", "port": 3306, "listenIp": "192.168.1.20"},
      "operations": []
    }
  ]
}
```

| 字段 | 类型与约束 |
| --- | --- |
| type、formatVersion | 固定字符串 `resourceList`、`1.0`，本格式独立于能力上报版本 |
| clientId | 字符串，必须与本次握手的设备标识完全一致 |
| revision | 正整数，每条连接从 1 开始递增，仅在本连接内比较 |
| resources | 必填数组，按 resourceId 唯一。缺失或 null 属于错误，空数组明确撤销全部资源 |
| resourceId、name、protocolId | 非空字符串，分别为稳定资源标识、显示名称和本机当前支持的协议标识 |
| openParams | 对象，完整固定的打开参数，须满足对应能力的打开 Schema |
| operations | 数组，逐项授权输入或输出。打开由资源本身授权，关闭始终允许清理，关闭参数固定为 `{}`，仅支持能以空对象关闭的能力 |
| direction、name | `input` 或 `output` 和对应方向的操作名，均为字符串 |
| fixed、allowedParams | 固定参数对象和允许调用方填写的顶层字段名数组。两者不得重叠，未列出的字段一律禁止 |

资源顶层字段均必填。仅当 operations 有条目时才要求每项包含 direction、name、fixed 和 allowedParams。同方向同名操作不得重复。TCP 和扩展按规则合并固定参数与调用参数，具体约束见[客户端资源访问控制](../client/docs/client-design.md#资源访问控制)。

解绑最后一个资源时发送如下消息，客户端清空目录并关闭相关会话。

```json
{"type":"resourceList","formatVersion":"1.0","clientId":"edge-01","revision":2,"resources":[]}
```

### 直接返回与授权

HTTP、MCP、CLI 和端口转发的资源必须保留空数组 `operations: []`。授权来自当前有效的资源绑定，`open` 的返回值由[能力快照](../client/docs/platform-capability-report.md)中的 `open.resultSchema` 描述。四种工具的新定义均拒绝非空操作列表，旧版输出操作不可作为备用调用入口。客户端不得因为 `operations` 为空而放开任意操作。

上述结果通过本地 JSON-RPC 响应交给发起方，不随能力快照或 `resourceAck` 回传平台。空的 `resources` 数组仍表示撤销所有资源。

### HTTP 与 MCP 单次调用

平台在 `openParams` 中下发完整动作。HTTP 和 MCP 的 `openParams.allowedParams` 必填，限定本地 `open` 请求中允许填写的业务字段，默认空数组。它与会话型协议的 `operations[].allowedParams` 相互独立。客户端应同时校验[打开参数和返回结构](../client/docs/platform-capability-report.md#http-与-mcp-能力)。

| 动作 | 固定字段 | 可选业务字段 | allowedParams 允许值 |
| --- | --- | --- | --- |
| HTTP | baseUrl、method、path，可选 headers | body 为 UTF-8 字符串 | `[]` 或 `["body"]` |
| MCP callTool | url、operation、name | arguments 为对象 | `[]` 或 `["arguments"]` |
| MCP listTools | url、operation、toolNames，工具名数组非空且不重复 | 无 | `[]` |

同一字段不能既固定又允许调用时传入。未指定 body 表示无请求体，未指定 arguments 视为空对象。listTools 不接受 name 或 arguments，callTool 不接受 toolNames。客户端只把业务字段发给目标服务，不转发授权配置。平台和客户端都拒绝缺少固定目标、混用动作字段或带旧版操作规则的定义。下发成功仅确认授权已安装，不报告目标服务的执行结果。

### CLI 命令下发

`protocolId` 为 `cli` 时，`openParams` 仅包含必填的 `argv`，格式见[CLI 打开参数](../client/docs/platform-capability-report.md#cli-打开参数)。平台发送拆分后的数组，设备保留每个参数的原值和顺序，不再次拆分或拼接。无参数的命令也使用数组，例如 `["whoami"]`。不发送本地程序别名、Shell 脚本或可供调用方填充的命令模板。

上例授权调用方打开 `test` 执行固定命令并直接取得输出和退出码。下发确认 `applied` 表示授权已安装。下发、重发或重连均不启动进程。只有本地调用方提交 `open` 且资源仍有效时，客户端才按下发的数组启动程序。程序不存在或缺少执行权限时，只向该次本地调用返回执行失败，不撤销其他资源。

### 应用与确认

1. 平台先回复能力上报成功，再下发按照[资源绑定规则](platform-design.md#绑定与生效)生成的列表。编辑、删除、绑定和解绑也会主动触发下发，无需等待下一次能力上报。平台按设备串行生成和发送最新状态，每次最多等待一个资源确认，等待期间的变更合并为下一份最新全量列表。
2. 客户端校验版本、身份、序号、唯一性、当前能力和固定参数后，原子替换整个目录。先阻止被删除或变更的资源继续调用，清理相关会话后再确认。未变化的资源保留会话。不能把新旧列表合并。
3. 任一条目非法时整份拒绝，清空可调用目录并关闭相关会话，避免保留旧授权。可关联时返回失败确认，无法解析身份或序号时关闭连接。平台显示失败原因，待修正定义、绑定或能力变化后发送更高序号的列表。旧连接消息和较小序号均不得改变当前目录，同序号重复消息只重发原确认。
4. 平台仅接受当前连接、当前设备和待确认序号匹配的结果。15 秒未确认时关闭连接，重连后重新上报和下发。资源确认与能力上报确认分别计时，互不替代。

客户端每次返回一条 JSON 文本消息。`type` 固定为 `resourceAck`，回传设备标识和序号。`status` 为 `applied` 或 `rejected`，失败时附带 `code` 和不含敏感参数的 `message`。

```json
{"type":"resourceAck","clientId":"edge-01","revision":1,"status":"applied"}
```

```json
{"type":"resourceAck","clientId":"edge-01","revision":3,"status":"rejected","code":"INVALID_RESOURCE_LIST","message":"test 的 openParams.argv 不能为空"}
```

错误码包括 `UNSUPPORTED_VERSION`、`CLIENT_ID_MISMATCH`、`INVALID_RESOURCE_LIST`（结构、重复标识或参数错误）和 `RESOURCE_UNAVAILABLE`（设备缺少所需协议或操作）。

## 4. 在线状态与数据一致性

- **在线判断**。平台每 30 秒发送 WebSocket Ping，客户端响应 Pong。连续 60 秒未收到 Pong 时平台关闭连接。正常关闭或检测到断线时立即移除该连接。客户端连续 60 秒未收到平台 Ping 时同样关闭连接。检测到断线时立即清空授权并关闭资源会话。心跳不写库，不改变 reportedAt。
- **上报失败**。整份快照校验通过后才按 clientId 覆盖保存。拒绝时保留本次连接的上一份有效数据。首次上报未成功时，reportedAt 和能力数量保持 null。成功上报空数组时数量为 0。
- **确认超时**。发送后 15 秒未收到回复，客户端关闭该连接并重连。若前一份已提交但确认丢失，重发只会替换同一设备的记录，不会新增设备或能力。
- **重连**。非主动退出导致的断线或临时握手失败，每隔 5 秒重试。断线期间不排队保存变化，重连后直接发送最新快照。客户端正常退出时停止重试并关闭连接。
- **连接隔离**。平台按 clientId 串行处理连接登记、快照提交和移除。只允许当前连接更新或移除自己的在线状态。重连后首份快照成功前，不向页面返回上次连接保存的能力。

## 5. 联调验收

| 场景 | 预期结果 |
| --- | --- |
| 未配置平台地址或平台暂不可达 | 可发现能力及注册扩展，资源列表为空，拒绝打开业务会话 |
| 错误令牌或相同 clientId 重复连接 | 拒绝新连接，原设备和数据不受影响 |
| 首次上报五项能力，扩展上线后又下线 | 页面最终显示当前五项，在途快照不会覆盖后续变化 |
| 先发送有效快照，再发送非法快照和合法空数组 | 拒绝非法快照时数据不变，空数组成功后数量为 0 |
| 长时间没有目录变化，心跳正常 | 设备保持在线，最近上报时间不变 |
| 平台重启，期间扩展发生变化 | 重连后只提交最新目录，等待期间不展示旧快照 |
| 平台主动解绑最后一个资源 | 下发空数组，客户端关闭已有会话并确认，后续调用被拒绝 |
| 列表包含未知协议或重复资源标识 | 整份拒绝并清空授权，平台显示下发失败 |
| 最新列表已应用后收到旧列表或旧连接确认 | 不恢复旧权限，不覆盖当前确认状态 |
| 资源下发与能力上报同时发生 | 双方按消息类型处理，两类确认互不混用 |
