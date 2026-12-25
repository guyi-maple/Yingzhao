# Yingzhao 设备平台

Java 平台展示当前在线设备及每台设备最近一次上报的能力。Go 客户端通过 WebSocket 主动连接。点击设备可查看协议、操作及 JSON Schema。平台按设备下发资源授权，客户端仅允许调用已生效的资源。

## 本地运行

使用 JDK 21、Maven 和 Docker Compose。在仓库根目录创建 `config/application.yml`，为每台设备配置独立令牌。示例密码和令牌仅供本地联调。

```yaml
yingzhao:
  device:
    tokens:
      "[edge-01]": "example-only"
```

方括号用于保留设备 ID 中的下划线等字符，客户端填写 `edge-01`。可用 `openssl rand -hex 32` 生成令牌。修改配置后重启平台。

在仓库根目录执行以下命令，先启动 PostgreSQL 并等待健康检查通过，再构建并启动平台。

```sh
docker compose -f deploy/compose.yaml up -d --wait
mvn clean package
java -jar target/Yingzhao-1.0-SNAPSHOT.jar
```

[Compose 配置](deploy/compose.yaml)只启动 PostgreSQL，首次启动时创建数据库和用户 `yingzhao`，端口仅绑定 `127.0.0.1:5432`。本地运行默认使用与 Compose 一致的凭据。如需自定义密码，请在首次启动前为 Compose 和 Java 进程设置相同的 `SPRING_DATASOURCE_PASSWORD`。运行 `docker compose -f deploy/compose.yaml down` 停止数据库并保留 `deploy/postgres-data/`，后续修改环境变量不会重置已有密码。

已有 PostgreSQL 时可跳过 Compose，使用 `SPRING_DATASOURCE_URL` 覆盖默认地址 `jdbc:postgresql://localhost:5432/yingzhao`。平台用户需要建表和更新表的权限，JPA 自动维护 `device_snapshot`、`device_resource` 和 `resource_binding` 表。

打开 [在线设备页面](http://localhost:8080/)。页面每 3 秒刷新。未配置 `yingzhao.device.tokens` 时不接受任何设备连接。设备令牌仅用于 WebSocket 握手，设备查询没有用户登录，请在可信网络中部署。管理接口仅供可信本机程序和同源管理页面使用，反向代理不得对外转发 `/api/resources` 及其子路径。跨网络接入时在平台前配置 TLS 和 WebSocket 转发，客户端使用 wss 地址。

在另一个终端按[客户端说明](client/README.md)构建并运行。本地程序通过 TCP 连接 `127.0.0.1:50052`，使用 JSON-RPC 2.0 调用客户端。

```sh
CLIENT_ID=edge-01 PLATFORM_TOKEN=example-only PLATFORM_URL=ws://127.0.0.1:8080 ./client/bin/client
```

每台设备需要独立的 CLIENT_ID 和令牌。在同一台主机运行多个客户端时还需区分 TCP_PORT 和 GRPC_PORT。客户端首次上线时可看到五个内置通道。注册或注销扩展后，展开的能力列表自动更新。断线后设备从列表移除，重连后等待新快照。

## 添加和调用资源

1. 在平台主机打开 [管理页面](http://localhost:8080/)，等待设备完成上报。选择“新建资源”，填写标识和显示名称，再选择设备上报的通信能力。
2. 例如创建 `health`，选择 HTTP，填写实际的 `baseUrl`，固定 `method` 为 `GET`、`path` 为 `/health`。不需要请求体时将 body 留空。不要在资源中填写凭据。
3. 保存定义后点击“绑定设备”，勾选兼容设备并保存。等该设备显示“已生效”，再按[本地调用示例](client/README.md#本地调用)使用 `resourceId` 调用资源。
4. 修改定义、解绑、删除或平台连接断开会使对应旧会话失效。设备拒绝整份列表时，该设备的全部授权暂停，修正定义或解除有问题的绑定后重新下发。

HTTP 和 MCP 资源只需一次 `open`，直接返回响应，无需 `output` 或 `close`。每个 MCP 资源固定一个动作，选择 `callTool` 时填写一个工具名，选择 `listTools` 时逐行填写可见工具名。列举工具不授予调用权限。

CLI 资源可直接在“命令”中填写 `echo 123456`，调用 `open` 后直接获得标准输出、标准错误和退出码。平台下发固定参数数组，设备在本地调用方打开资源时启动程序。请仅向可信管理员开放资源管理，设备进程应使用最小必要权限。

升级时同时更新平台和客户端。旧 HTTP、MCP、CLI 和端口转发资源必须由管理员重新编辑并保存，确认允许直接返回结果后才会再次下发。旧程序别名不会自动执行。旧客户端不会执行资源限制，新客户端不再接受按协议和目标地址直接打开会话的请求。

- [平台设计和管理接口](docs/platform-design.md)
- [连接、确认和重连规则](docs/device-connection.md)
- [上报数据格式](client/docs/platform-capability-report.md)
