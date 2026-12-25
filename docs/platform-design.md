# Yingzhao 平台设计

平台由仓库根目录的 Java 主项目承载。首版只提供一个只读页面，回答两个问题：当前有哪些设备连接到平台？每台设备最近一次成功上报了哪些能力？

## 1. 范围与技术选型

| 项目 | 设计 |
| --- | --- |
| 主项目 | 沿用根目录 `pom.xml` 和 `src/`，根包为 `cc.guyimaple.yingzhao` |
| 运行环境 | Java 21、Spring Boot 4.2.1 |
| 数据访问 | Spring Data JPA、PostgreSQL |
| 展示 | 主项目提供设备列表与能力详情，浏览器只读查询 |
| 设备侧 | 沿用 `client/` 下 Go 客户端的[能力上报数据格式](../client/docs/platform-capability-report.md) |

本期不提供远程调用、设备配置、扩展管理、资源编排、离线设备列表或历史快照查询。页面中的 open、close、input、output 仅用于描述能力，不生成操作按钮。

## 2. 页面展示

进入页面后列出所有已连接设备。选中一行，在同一页面展开该设备的能力。页面定期刷新列表，选中设备的上报时间变化时同步刷新详情。设备断开后移除对应行并收起详情。没有连接时显示“暂无已连接设备”。

| 设备标识 | 连接时间 | 最近上报时间 | 能力数量 |
| --- | --- | --- | --- |
| edge-01 | 10:00:00 | 10:03:12 | 5 |
| edge-02 | 10:01:00 | 10:01:02 | 0 |
| edge-03 | 10:03:15 | 等待首次上报 | — |

示例中 edge-02 已明确上报空数组，edge-03 尚未上报。两者均已连接。

能力详情按上报内容展示。以下是 edge-01 的示例，实际条目由设备决定。

| 协议标识 | 名称 | 输入操作 | 输出操作 |
| --- | --- | --- | --- |
| http | HTTP | — | request |
| mcp | MCP | — | listTools、callTool |
| tcp | TCP | receive | send |
| cli | CLI | read | write |
| port-forward | TCP 端口转发 | address | — |

展开某项能力可查看打开和关闭的 paramsSchema、各输入输出操作的名称、描述及 paramsSchema，以及可选的 messageSchema 和 resultSchema。Schema 以格式化 JSON 文本展示。第三方扩展使用同样的展示逻辑，平台无需维护协议枚举。例如端口转发只展示地址消息的结构，不展示运行中的转发地址。

## 3. 设备连接与上报

平台按单实例部署。设备主动连接 WebSocket 端点 `/ws/devices/{clientId}`。认证成功后登记在线，每个 clientId 只接受一条有效连接。平台根据连接状态和心跳判断在线状态。

客户端在首次连接、重连和能力目录变化时发送完整快照。平台校验后整体替换该设备的能力，事务提交后确认。断开后设备从列表移除。重连时等待新快照，不展示旧记录。

双方的配置、握手、确认格式和异常处理遵循[设备连接与能力上报协议](device-connection.md)。快照字段遵循[客户端能力上报数据格式](../client/docs/platform-capability-report.md)。

## 4. 平台数据模型

连接状态保存在进程内，以 clientId 索引当前连接、连接时间和本次连接的最近成功上报时间。PostgreSQL 通过 JPA 保存每台设备最近一份有效快照。能力只随设备整体读取和替换，使用一张表 `device_snapshot` 即可。

| 字段 | PostgreSQL 类型 | 说明 |
| --- | --- | --- |
| client_id | text，主键 | 对应 clientId，每台设备最多一行 |
| format_version | text，非空 | 对应 formatVersion |
| capabilities | jsonb，非空 | 完整能力数组，保留所有操作及嵌套 Schema |
| reported_at | timestamptz，非空 | 平台最近一次成功接收并保存快照的时间 |

每份快照在一个事务内写入，提交成功后更新当前连接的上报时间。设备列表以有效连接为准，仅对本次连接已成功上报的设备读取能力数量和详情。数据库不保存在线标记、会话、凭据或业务数据。

## 5. 页面只读接口

| 请求 | 返回内容 |
| --- | --- |
| `GET /api/devices` | 已连接设备数组，每项包含 clientId、connectedAt、reportedAt、capabilityCount。无设备返回空数组 |
| `GET /api/devices/{clientId}` | 指定在线设备的 clientId、connectedAt、reportedAt、formatVersion 和 capabilities。设备已断开或不存在时返回 404 |

等待首次上报时，reportedAt、capabilityCount、formatVersion 和 capabilities 在各自响应中取 null。收到有效空快照后，capabilityCount 为 0，capabilities 为 `[]`。接口时间使用带时区的 ISO 8601 字符串。

## 6. 验收场景

| 场景 | 预期 |
| --- | --- |
| 两台设备同时连接，上报不同能力 | 列表显示两行，切换设备时详情互不混用 |
| 设备上报五个内置通道和第三方扩展 | 展示全部六项及其 Schema，允许单个方向的操作列表为空 |
| 新快照移除扩展，随后又上报空数组 | 能力数量依次变为 5 和 0，设备仍在列表中 |
| 收到格式错误或设备标识不匹配的快照 | 已展示的有效能力和最近上报时间保持不变 |
| 设备断开后重新连接 | 断开后列表移除该设备，重连后在首次上报前不展示旧能力 |
