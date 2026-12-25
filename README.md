# Yingzhao 设备平台

Java 平台展示当前在线设备及每台设备最近一次上报的能力。Go 客户端通过 WebSocket 主动连接。页面只读，点击设备查看协议和操作，再展开协议查看 JSON Schema。

## 本地运行

使用 JDK 21、Maven 和 PostgreSQL。先创建数据库 `yingzhao`，为平台数据库用户授予创建和更新表的权限。默认 JDBC 地址为 `jdbc:postgresql://localhost:5432/yingzhao`，可通过 `SPRING_DATASOURCE_URL` 覆盖。JPA 管理 `device_snapshot` 表。

在仓库根目录创建 `config/application.yml`，为每台设备配置独立令牌。示例密码和令牌仅供本地联调。

```yaml
yingzhao:
  device:
    tokens:
      "[edge-01]": "example-only"
```

方括号用于保留设备 ID 中的下划线等字符，客户端填写 `edge-01`。可用 `openssl rand -hex 32` 生成令牌。修改配置后重启平台。

在仓库根目录执行以下命令。

```sh
mvn clean package
export SPRING_DATASOURCE_USERNAME=yingzhao
export SPRING_DATASOURCE_PASSWORD='替换为本地数据库密码'
java -jar target/Yingzhao-1.0-SNAPSHOT.jar
```

打开 [在线设备页面](http://localhost:8080/)。页面每 3 秒刷新。未配置 `yingzhao.device.tokens` 时不接受任何设备连接。设备令牌仅用于 WebSocket 握手，页面和两个只读接口没有用户登录，请在可信网络中部署。跨网络接入时在平台前配置 TLS 和 WebSocket 转发，客户端使用 wss 地址。

在另一个终端按[客户端说明](client/README.md)构建并运行，保持标准输入打开。也可以在 MCP 宿主中为客户端配置相同的环境变量。

```sh
CLIENT_ID=edge-01 PLATFORM_TOKEN=example-only PLATFORM_URL=ws://127.0.0.1:8080 ./client/bin/client
```

每台设备需要独立的 CLIENT_ID 和令牌。在同一台主机运行多个客户端时还需区分 GRPC_PORT。客户端首次上线时可看到五个内置通道。注册或注销扩展后，展开的能力列表自动更新。断线后设备从列表移除，重连后等待新快照。

- [平台设计及只读接口](docs/platform-design.md)
- [连接、确认和重连规则](docs/device-connection.md)
- [上报数据格式](client/docs/platform-capability-report.md)
