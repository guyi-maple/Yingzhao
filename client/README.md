# Yingzhao 设备客户端

使用 Go 1.24 或更高版本。在仓库根目录构建客户端。

```sh
cd client
go test ./...
go build -buildvcs=false -o bin/client .
```

将 MCP 宿主的启动命令设为 `client/bin/client` 的绝对路径。无参数或传入 `mcp` 均启动 stdio MCP Server。标准输入结束时退出。

| 环境变量 | 默认值 | 用途 |
| --- | --- | --- |
| CLIENT_ID | local | 接入平台时需显式指定唯一标识，仅使用字母、数字、短横线和下划线 |
| PLATFORM_URL | 空 | WebSocket 基础地址，如 wss://platform.example.com，不含设备路径 |
| PLATFORM_TOKEN | 空 | 与平台 `yingzhao.device.tokens` 中本设备标识对应的独立令牌 |
| GRPC_PORT | 50051 | 扩展注册端口，仅监听 127.0.0.1。并行启动多个客户端时分配不同端口 |
| CLI_PROGRAMS | {} | 本机授权的程序映射，默认不允许启动任何程序 |
| EXTENSION_TOKENS | {} | JSON 对象，以协议标识为键、非空注册令牌为值。默认不接受任何扩展 |

启动和能力目录变更时，完整快照打印到 stderr。stdout 只输出 MCP 消息。未设置 PLATFORM_URL 时仅在本地运行。配置平台后，客户端后台连接并同步能力目录，平台断开不影响本地调用。配置示例见[平台启动说明](../README.md)。

## 本地调用

通过 MCP 工具 `capabilities` 查看五个内置通道和已注册的扩展。使用 `open` 打开会话，之后的 `output`、`input` 和 `close` 都使用返回的 sessionId。下表中的 S1 需要替换为实际会话标识。

| MCP 工具 | 参数示例 |
| --- | --- |
| open | `{"protocolId":"http","params":{"baseUrl":"http://127.0.0.1:8080"}}` |
| output | `{"sessionId":"S1","operation":"request","params":{"method":"GET","path":"/health"}}` |
| close | `{"sessionId":"S1","params":{}}` |

- HTTP 的请求体为 UTF-8 文本，响应中的 base64 标识 body 是否经过 Base64 编码。
- MCP 通道通过 Streamable HTTP 访问目标 MCP 服务。打开时填写 url，输出操作为 listTools 和 callTool。callTool 参数包括 name 和可选的 arguments。
- TCP 打开时填写 host 和 port。send 的 data 及 receive 返回的 data 使用 Base64。receive 每次读取一个字节片段，timeoutMs 为 0 或省略时持续等待。

### CLI 通道

在 MCP 宿主的环境变量中设置 `CLI_PROGRAMS`，例如 `{"echo-lines":["/bin/cat"]}`。每个数组首项为可执行文件的绝对路径，其余为固定参数。仅授权可信程序，调用方可以向它的标准输入写入任意文本。

| MCP 工具 | 参数示例 |
| --- | --- |
| open | `{"protocolId":"cli","params":{"program":"echo-lines"}}` |
| output | `{"sessionId":"S1","operation":"write","params":{"text":"hello\n"}}` |
| input | `{"sessionId":"S1","operation":"read","params":{"timeoutMs":2000}}` |

write 不自动添加换行。read 返回 stream（stdout 或 stderr）和 text，超时后仍可继续读取。进程自然退出后可读完已产生的消息，随后读取返回 EOF。close 结束会话并回收子进程。

### TCP 端口转发

| MCP 工具 | 参数示例 |
| --- | --- |
| open | `{"protocolId":"port-forward","params":{"host":"127.0.0.1","port":8080}}` |
| input | `{"sessionId":"S1","operation":"address","params":{}}` |

外部程序直接连接返回的 endpoint 消息中的 ip 和 port。默认仅监听 127.0.0.1。显式指定 listenIp 时，能访问该地址和端口的程序都能连接目标，请限制网络来源。此通道没有 output 操作。关闭会话会释放端口并断开所有转发连接。

## 第三方扩展

按 [extension.proto](extension.proto) 建立双向流。每个 StringValue 的 value 是一个 JSON 对象的序列化文本。仅在可信本机使用，调用方拥有客户端进程可访问的网络权限。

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

每条请求回复一次并原样返回 requestId。Open、Close 和无业务结果的 Output 成功时可以省略 result。失败时改用 error 字符串。Input 返回独立消息。扩展自行处理目标协议上的请求关联，关闭会话时应结束未完成的调用。发送 `{"type":"Unregister"}` 后继续处理已有会话，直至客户端结束流。

完整约定见[客户端主体设计](docs/client-design.md)和 [gRPC 扩展设计](docs/grpc-extension.md)。
