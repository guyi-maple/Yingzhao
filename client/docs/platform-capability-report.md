# 客户端能力上报数据格式

[客户端主体](client-design.md)使用同一份完整 JSON 快照为本地 MCP 能力查询、控制台输出和平台上报提供数据。内置通道与[第三方 gRPC 扩展](grpc-extension.md)使用相同格式。本文定义快照内容。连接、发送时机和平台回复见[设备连接与能力上报协议](../../docs/device-connection.md)。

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
| open | 对象 | 打开会话，paramsSchema 描述目标端点和初始化配置 |
| close | 对象 | 关闭会话，paramsSchema 描述关闭时允许传入的参数 |
| input | 操作数组 | 读取独立消息或事件的操作，允许为空数组 |
| output | 操作数组 | 向会话提交指令或发送数据的操作，允许为空数组 |

六个字段均必填。打开和关闭各有一个固定入口。input 和 output 至少有一个非空。仅提供输入的端口转发通道填写 `"output": []`。没有独立输入的实现（如仅提供查询的 MySQL 扩展）填写 `"input": []`，不可省略该字段或填写 null。操作方向遵循[统一通信协议抽象](protocol-model.md)。

### 输入和输出操作

| 字段 | 必填 | 含义 |
| --- | --- | --- |
| operation | 是 | 稳定的操作标识，同一协议同一方向内唯一，区分大小写 |
| description | 否 | 面向调用方的操作说明 |
| paramsSchema | 是 | 调用该操作时由调用方填写的参数结构 |
| resultSchema | 否 | 仅用于 output，描述该次调用成功时直接返回的业务结果。省略时仅确认接受 |
| messageSchema | 否 | 仅用于 input，描述读取到的消息内容。若一种读取操作可返回多类消息，可用 oneOf 区分 |

例如 MQTT 订阅操作的 resultSchema 描述订阅确认，独立输入 receive 的 messageSchema 描述后续收到的主题和消息内容。平台依据字段是否存在识别输出行为，不要求实现上报请求与响应的关联方式。

内置 cli 通道的 open.paramsSchema 声明 program，output 中的 write 声明 text，input 中的 read 声明可选的 timeoutMs。read 的 messageSchema 包含 stream 和 text 两个必填字符串，stream 取值为 stdout 或 stderr。快照不包含本地可执行文件路径、启动参数或进程输出。

### 端口转发能力

下列对象是 capabilities 数组中的一项。快照只描述地址消息的结构，实际监听地址由会话的 `input.address` 返回。[端口转发通道](client-design.md#端口转发通道)中的目标 port 与消息中的监听 port 分别属于连接的两端。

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
    }
  },
  "close": {"paramsSchema":{"type":"object","properties":{},"additionalProperties":false}},
  "input": [{
    "operation": "address",
    "paramsSchema": {"type":"object","properties":{},"additionalProperties":false},
    "messageSchema": {
      "type": "object",
      "properties": {
        "type": {"const":"endpoint"},
        "ip": {"type":"string","anyOf":[{"format":"ipv4"},{"format":"ipv6"}]},
        "port": {"type":"integer","minimum":1,"maximum":65535}
      },
      "required": ["type","ip","port"],
      "additionalProperties": false
    }
  }],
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
