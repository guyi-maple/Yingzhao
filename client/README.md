# Yingzhao 设备客户端

使用 Go 1.24 或更高版本。在仓库根目录构建客户端。

```sh
cd client
go test ./...
go build -buildvcs=false -o bin/client .
./bin/client
```

客户端独立运行，标准输入关闭后继续服务。按 Ctrl+C 退出。调用端口仅监听本机回环地址，不做身份认证，请在可信主机上运行。

| 环境变量 | 默认值 | 用途 |
| --- | --- | --- |
| CLIENT_ID | local | 接入平台时需显式指定唯一标识，仅使用字母、数字、短横线和下划线 |
| PLATFORM_URL | 空 | WebSocket 基础地址，如 wss://platform.example.com，不含设备路径 |
| PLATFORM_TOKEN | 空 | 与平台 `yingzhao.device.tokens` 中本设备标识对应的独立令牌 |
| TCP_PORT | 50052 | 本地 JSON-RPC 调用端口，范围 1 至 65535。端口无效或被占用时启动失败 |
| GRPC_PORT | 50051 | 扩展注册端口，仅监听 127.0.0.1。并行启动多个客户端时分配不同端口 |
| EXTENSION_TOKENS | {} | JSON 对象，以协议标识为键、非空注册令牌为值。默认不接受任何扩展 |

启动和能力目录变更时，完整快照打印到 stderr。调用响应仅写回对应的 TCP 连接。未连接平台或未收到有效资源列表时只能查询目录和注册扩展。检测到断线立即清空授权并关闭业务会话，重连后等待新列表。配置示例见[平台启动说明](../README.md)。

## 本地调用

以下示例假设平台已定义并下发 `111`、`test` 和 `db-forward` 资源，分别对应固定的 HTTP 接口、回显程序和 TCP 转发目标。在另一个终端运行 `nc 127.0.0.1 50052`，逐行输入以下请求。每条请求和响应都是一行 UTF-8 JSON，以 LF 结束。

```jsonl
{"jsonrpc":"2.0","id":"1","method":"capabilities","params":{}}
{"jsonrpc":"2.0","id":"2","method":"resources","params":{}}
{"jsonrpc":"2.0","id":"3","method":"open","params":{"resourceId":"111"}}
```

响应的 `id` 对应请求编号。同一连接可以并发调用，未完成的请求需使用不同的非空字符串编号。成功时读取 `result`，失败时查看 `error.code` 和 `error.message`。会话只在创建它的连接上有效，断开即释放。协议细节见[客户端主体设计](docs/client-design.md)。

通过 `capabilities` 查看设备能力，通过 `resources` 查看已授权资源。HTTP、MCP 和 CLI 在一次 `open` 中完成执行，不返回 `sessionId`，无需 `output` 或 `close`。升级后请在平台核对并重新保存旧定义，原绑定保留。

### HTTP 和 MCP

上面的第三条请求会立即访问资源 `111` 指定的接口。返回的 `result` 包含 `status`、`headers`、`body` 和 `base64`。HTTP 4xx 和 5xx 也会返回完整响应。`base64` 为 true 时请对响应体做 Base64 解码。

MCP 使用 Streamable HTTP。每个资源固定一个动作。假设 `inventory` 已绑定到指定工具并允许填写 `arguments`，`inventory-tools` 单独授权列举可见工具，以下两行可分别独立调用。

```jsonl
{"jsonrpc":"2.0","id":"4","method":"open","params":{"resourceId":"inventory","params":{"arguments":{"sku":"A1"}}}}
{"jsonrpc":"2.0","id":"5","method":"open","params":{"resourceId":"inventory-tools"}}
```

只有 `resources` 中的 `allowedParams` 明确允许时，才能在内层 `params` 传入 HTTP 的 `body`（UTF-8 字符串）或 MCP 的 `arguments`（JSON 对象）。参数已固定时只传 `resourceId`。

### TCP 通道

TCP 的 host 和 port 由平台固定。打开后使用返回的 `sessionId` 调用 `output.send`、`input.receive` 和 `close`。send 的 data 及 receive 返回的 data 使用 Base64。receive 每次读取一个字节片段，timeoutMs 为 0 或省略时持续等待。

### CLI 通道

在平台创建资源 `test`，命令填写 `echo 123456789`，保存并绑定设备。CLI 不需要选择输入输出操作。旧资源升级后需重新保存。连接 `nc 127.0.0.1 50052` 后发送第一行，第二行是预期响应。

```jsonl
{"jsonrpc":"2.0","id":"1","method":"open","params":{"resourceId":"test"}}
{"id":"1","jsonrpc":"2.0","result":{"stdout":"123456789\n","stderr":"","exitCode":0}}
```

每次打开都会执行一次命令，等待退出后直接返回，保留换行，无需 sessionId、read 或 close。程序退出码非零时也会返回两个输出流和退出码。程序不存在或无执行权限时返回 -32003。调用连接断开或授权失效会中止执行。

命令参数由平台固定，含空格的参数用引号分组，不进行 Shell 展开。程序名通过设备的 PATH 查找，也可使用绝对路径。仅支持一次性命令，不提供交互式标准输入。

### TCP 端口转发

打开成功后直接返回转发地址和会话标识。保持调用连接，外部程序使用返回的 ip 和 port。用完后将 S1 替换为实际会话标识再关闭。

```jsonl
{"jsonrpc":"2.0","id":"1","method":"open","params":{"resourceId":"db-forward"}}
{"jsonrpc":"2.0","id":"1","result":{"sessionId":"S1","ip":"127.0.0.1","port":41027}}
{"jsonrpc":"2.0","id":"2","method":"close","params":{"sessionId":"S1","params":{}}}
```

默认仅监听 127.0.0.1。显式指定 listenIp 时，能访问该地址和端口的程序都能连接目标，请限制网络来源。此通道没有 output 操作。关闭会话会释放端口并断开所有转发连接。

## 第三方扩展

按 [extension.proto](extension.proto) 建立双向流。每个 StringValue 的 value 是一个 JSON 对象的序列化文本。仅在可信本机使用，扩展注册仅增加能力，平台绑定资源后才能由本地调用方使用。

例如为 dev.echo 配置独立令牌后启动客户端。实际部署请替换示例令牌。

```sh
EXTENSION_TOKENS='{"dev.echo":"example-only"}' ./bin/client
```

扩展发送的第一条消息如下。

```json
{
  "type": "Register",
  "apiVersion": "v1",
  "protocolId": "dev.echo",
  "token": "example-only",
  "name": "Echo",
  "openParams": {"type":"object","additionalProperties":false},
  "input": [],
  "operations": [{
    "operation": "echo",
    "paramsSchema": {"type":"object","properties":{"text":{"type":"string"}},"required":["text"]},
    "resultSchema": {"type":"object","properties":{"text":{"type":"string"}},"required":["text"]}
  }]
}
```

注册成功后收到 `{"type":"Registered"}`。注册失败时流以 gRPC 错误结束。客户端发来的 Open、Output、Input、Close 都带有 requestId、sessionId、operation、params。Open 和 Close 的 operation 为空字符串。

以下两行依次为客户端发出的 Output 和扩展的回复。

```json
{"type":"Output","sessionId":"S1","requestId":"R2","operation":"echo","params":{"text":"hello"}}
```

```json
{"type":"Reply","requestId":"R2","result":{"text":"hello"}}
```

每条请求回复一次并原样返回 requestId。Open、Close 和无业务结果的 Output 成功时可以省略 result。失败时改用 error 字符串。Input 返回独立消息。扩展自行处理目标协议上的请求关联，关闭会话时应结束未完成的调用。发送 `{"type":"Unregister"}` 后客户端会撤销相关授权并关闭会话，扩展处理关闭请求直至流结束。

完整约定见[客户端主体设计](docs/client-design.md)和 [gRPC 扩展设计](docs/grpc-extension.md)。
