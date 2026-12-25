# 客户端能力上报数据格式

[客户端主体](client-design.md)使用同一份完整 JSON 快照为本地 TCP 调用 `capabilities` 的 `result`、控制台输出和平台上报提供数据。内置通道与[第三方 gRPC 扩展](grpc-extension.md)使用相同格式。快照只描述协议能力，不包含资源定义或授权。连接、上报确认及反向下发的资源列表见[设备连接、能力上报与资源下发协议](../../docs/device-connection.md)。

## 1. 上报对象

| 字段 | 类型 | 含义 |
| --- | --- | --- |
| formatVersion | 字符串 | 上报格式版本，本文为 1.0，独立于 gRPC 扩展接口版本 |
| clientId | 字符串 | 设备客户端的唯一标识，当前由本地配置提供 |
| capabilities | 数组 | 该客户端当前可用的完整能力列表，空数组表示没有可用能力 |

三个字段均必填。每份上报都是完整快照，未列出的能力表示当前不可用。平台用 clientId 和 protocolId 共同定位一项能力。

## 2. 单项能力

| 字段 | 类型 | 含义 |
| --- | --- | --- |
| protocolId | 字符串 | 客户端内唯一的协议标识，如 http、mcp、tcp、cli、port-forward 或 acme.coap |
| name | 字符串 | 展示名称 |
| open | 对象 | paramsSchema 描述固定打开参数，可选 resultSchema 描述 open 的完整返回值 |
| close | 对象 | 关闭会话，paramsSchema 描述关闭时允许传入的参数 |
| input | 操作数组 | 读取独立消息或事件的操作，允许为空数组 |
| output | 操作数组 | 向会话提交指令或发送数据的操作，允许为空数组 |

六个字段均必填。打开和关闭各有一个固定入口。HTTP、MCP、CLI 和端口转发必须声明有效的 open.resultSchema，并同时上报空的 input 和 output 数组。其他协议仍要求至少一侧有操作。没有独立输入的实现（如仅提供查询的 MySQL 扩展）填写 `"input": []`，不可省略该字段或填写 null。操作方向遵循[统一通信协议抽象](protocol-model.md)。

### 输入和输出操作

| 字段 | 必填 | 含义 |
| --- | --- | --- |
| operation | 是 | 稳定的操作标识，同一协议同一方向内唯一，区分大小写 |
| description | 否 | 面向调用方的操作说明 |
| paramsSchema | 是 | 调用该操作时由调用方填写的参数结构 |
| resultSchema | 否 | 在输入输出操作中仅用于 output，描述该次调用成功时直接返回的业务结果。省略时仅确认接受 |
| messageSchema | 否 | 仅用于 input，描述读取到的消息内容。若一种读取操作可返回多类消息，可用 oneOf 区分 |

例如 MQTT 订阅操作的 resultSchema 描述订阅确认，独立输入 receive 的 messageSchema 描述后续收到的主题和消息内容。平台依据字段是否存在识别输出行为，不要求实现上报请求与响应的关联方式。

### HTTP 与 MCP 能力

两种协议都上报 `input: []`、`output: []`。保留统一的 close.paramsSchema 空对象定义，不对调用方暴露会话。open.paramsSchema 用于校验[平台下发的打开参数](../../docs/device-connection.md#http-与-mcp-单次调用)，open.resultSchema 描述本地调用直接返回的业务对象。两个 Schema 都不包含 sessionId。各字段约束如下。

| 协议 | open.paramsSchema | open.resultSchema |
| --- | --- | --- |
| http | 必填 baseUrl、method、path 和 allowedParams。可选 headers 为字符串值映射，body 为字符串。baseUrl 为 HTTP(S) 服务地址，method 非空，path 为以单斜线开头的固定路径 | 必填 status 整数、headers 字符串数组值映射、body 字符串、base64 布尔值 |
| mcp | 必填 HTTP(S) 地址 url、操作 operation 和 allowedParams。按 operation 使用互斥分支校验 | 按动作返回工具列表或工具执行结果，不添加会话外层 |
| mcp · listTools | 必填 toolNames 非空数组，每项为唯一非空字符串。allowedParams 仅允许空数组 | 必填 tools 数组，保留每个可见工具的描述及输入 Schema |
| mcp · callTool | 必填非空工具名 name，可选对象 arguments | 必填 content 数组，可选布尔值 isError，保留服务返回的结构化结果等扩展字段 |

打开参数的根类型均为 object，拒绝未声明的字段。allowedParams 为不重复的字符串数组，HTTP 仅可授权 body，MCP 调用工具仅可授权 arguments。固定字段与可传字段互斥。MCP 的打开参数用 oneOf 区分两种动作，结果按对应分支校验。平台校验结果结构时须识别分支，不能只检查顶层 properties。旧版仅在 output 上声明返回结果的设备不支持新定义。

### CLI 打开参数

内置 `cli` 通道的 `open.paramsSchema` 如下。设备无需本地命令清单即可上报，平台按此结构校验[下发的命令](../../docs/device-connection.md#cli-命令下发)。

```json
{
  "type": "object",
  "properties": {
    "argv": {
      "type": "array",
      "minItems": 1,
      "prefixItems": [{"type": "string", "minLength": 1}],
      "items": {"type": "string"}
    }
  },
  "required": ["argv"],
  "additionalProperties": false
}
```

首项不能是纯空白，所有项均不得包含空字符或换行。旧的 `program` 字段不再接受。CLI 的 input、output 都为空数组。下列 `open.resultSchema` 描述命令执行结束后一次返回的结果。快照不包含实际命令、参数和进程输出。

```json
{
  "type": "object",
  "properties": {
    "stdout": {"type": "string"},
    "stderr": {"type": "string"},
    "exitCode": {"type": "integer"}
  },
  "required": ["stdout", "stderr", "exitCode"],
  "additionalProperties": false
}
```

### 端口转发能力

下列对象是 capabilities 数组中的一项。快照只描述打开结果的结构，实际监听地址由 `open` 直接返回。[端口转发通道](client-design.md#端口转发通道)中的目标 port 与消息中的监听 port 分别属于连接的两端。

```json
{
  "protocolId": "port-forward",
  "name": "TCP 端口转发",
  "open": {
    "paramsSchema": {
      "type": "object",
      "properties": {
        "host": {"type":"string","minLength":1},
        "port": {"type":"integer","minimum":1,"maximum":65535},
        "listenIp": {"type":"string","anyOf":[{"format":"ipv4"},{"format":"ipv6"}],"default":"127.0.0.1"}
      },
      "required": ["host","port"],
      "additionalProperties": false
    },
    "resultSchema": {
      "type": "object",
      "properties": {
        "sessionId": {"type":"string","minLength":1},
        "ip": {"type":"string","anyOf":[{"format":"ipv4"},{"format":"ipv6"}]},
        "port": {"type":"integer","minimum":1,"maximum":65535}
      },
      "required": ["sessionId","ip","port"],
      "additionalProperties": false
    }
  },
  "close": {"paramsSchema":{"type":"object","properties":{},"additionalProperties":false}},
  "input": [],
  "output": []
}
```

### Schema 约定

- 采用 JSON Schema Draft 2020-12。每个 Schema 独立解析，使用内联定义，引用限定在当前 Schema 内。
- paramsSchema 的根类型为 object。properties 定义参数，required 指定必填项。无参数时使用 `{"type":"object","properties":{},"additionalProperties":false}`，只接受空对象。
- 操作标识和会话 ID 属于调用上下文，无需在各操作的参数中重复声明。
- 只上报参数定义，不携带实际目标地址、凭据或业务数据。敏感参数不得通过示例或默认值泄露。

## 3. 上报示例

以下示例为便于阅读省略了五个内置通道，只展示 acme.coap 的定义。实际客户端应将所有可用内置实现和扩展逐项放入同一个 capabilities 数组。

```json
{
  "formatVersion": "1.0",
  "clientId": "edge-01",
  "capabilities": [
    {
      "protocolId": "acme.coap",
      "name": "CoAP",
      "open": {
        "paramsSchema": {
          "type": "object",
          "properties": {
            "host": { "type": "string", "minLength": 1 },
            "port": { "type": "integer", "minimum": 1, "maximum": 65535 }
          },
          "required": ["host", "port"],
          "additionalProperties": false
        }
      },
      "close": {
        "paramsSchema": {
          "type": "object",
          "properties": {},
          "additionalProperties": false
        }
      },
      "input": [],
      "output": [
        {
          "operation": "GET",
          "description": "读取指定路径的资源",
          "paramsSchema": {
            "type": "object",
            "properties": {
              "path": { "type": "string", "pattern": "^/" }
            },
            "required": ["path"],
            "additionalProperties": false
          },
          "resultSchema": {
            "type": "object",
            "properties": {
              "code": { "type": "string" },
              "payload": { "type": "string", "contentEncoding": "base64" }
            },
            "required": ["code", "payload"],
            "additionalProperties": false
          }
        }
      ]
    }
  ]
}
```

## 4. 与现有能力描述的对应关系

| 能力来源 | 上报字段 |
| --- | --- |
| 内置实现的协议标识或第三方注册的 protocolId、name | 原样填写 protocolId、name |
| 注册描述中的 openParams | 转为 open.paramsSchema |
| 当前无参数的关闭操作 | close.paramsSchema 使用只接受空对象的定义 |
| 注册描述中的 input | 保留独立输入操作的参数和 messageSchema。没有独立输入时上报空数组 |
| 注册描述中的 operations | 映射为 output，保留各操作的 paramsSchema 和可选 resultSchema |

内置实现使用相同的字段约定。客户端不为输出结果自动添加 receive 操作。
