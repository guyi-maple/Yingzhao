package cc.guyimaple.yingzhao;

import cc.guyimaple.yingzhao.Devices.Connection;
import cc.guyimaple.yingzhao.Devices.Detail;
import cc.guyimaple.yingzhao.device.config.DeviceProperties;
import cc.guyimaple.yingzhao.resource.service.ResourceService;
import org.springframework.transaction.event.TransactionalEventListener;
import lombok.RequiredArgsConstructor;
import org.springframework.http.*;
import org.springframework.http.server.ServerHttpRequest;
import org.springframework.http.server.ServerHttpResponse;
import org.springframework.http.server.ServletServerHttpResponse;
import org.springframework.scheduling.annotation.Scheduled;
import org.springframework.stereotype.Component;
import org.springframework.web.socket.*;
import org.springframework.web.socket.config.annotation.WebSocketConfigurer;
import org.springframework.web.socket.config.annotation.WebSocketHandlerRegistry;
import org.springframework.web.socket.handler.TextWebSocketHandler;
import org.springframework.web.socket.server.HandshakeInterceptor;
import tools.jackson.databind.ObjectMapper;
import tools.jackson.databind.JsonNode;

import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;
import java.time.Instant;
import java.time.temporal.ChronoUnit;
import java.util.Map;

/** 负责设备 WebSocket 鉴权、连接管理和能力快照接收。 */
@Component
@RequiredArgsConstructor
class DeviceSocket extends TextWebSocketHandler implements WebSocketConfigurer, HandshakeInterceptor {
    private final ResourceService resources;
    private final Devices devices;
    private final Snapshots snapshots;
    private final ObjectMapper json;
    private final DeviceProperties properties;

    /** 注册设备连接路径，并在握手前执行鉴权。 */
    @Override
    public void registerWebSocketHandlers(WebSocketHandlerRegistry registry) {
        registry.addHandler(this, "/ws/devices/{clientId}").addInterceptors(this);
    }

    /** 校验设备令牌，仅为首次连接的设备登记会话。 */
    @Override
    public boolean beforeHandshake(ServerHttpRequest request, ServerHttpResponse response,
                                   WebSocketHandler handler, Map<String, Object> attributes) {
        String path = request.getURI().getPath();
        String id = path.substring(path.lastIndexOf('/') + 1);
        String header = request.getHeaders().getFirst(HttpHeaders.AUTHORIZATION);
        String token = properties.getTokens().get(id);
        if (header == null || !header.startsWith("Bearer ")) {
            response.setStatusCode(HttpStatus.UNAUTHORIZED);
        } else if (!id.matches("[a-zA-Z0-9_-]+") || id.equals("local") || token == null || token.isBlank()
                || !MessageDigest.isEqual(token.getBytes(StandardCharsets.UTF_8),
                        header.substring(7).getBytes(StandardCharsets.UTF_8))) {
            response.setStatusCode(HttpStatus.FORBIDDEN);
        } else {
            var device = new Connection(id);
            if (devices.online.putIfAbsent(id, device) == null) {
                attributes.put("device", device);
                request.getAttributes().put("device", device);
                return true;
            }
            response.setStatusCode(HttpStatus.CONFLICT);
        }
        return false;
    }

    /** 握手失败时释放预先登记的连接。 */
    @Override
    public void afterHandshake(ServerHttpRequest request, ServerHttpResponse response,
                               WebSocketHandler handler, Exception error) {
        var device = (Connection) request.getAttributes().get("device");
        if (device != null && (error != null || ((ServletServerHttpResponse) response).getServletResponse().getStatus() != 101)) {
            devices.online.remove(device.id, device);
        }
    }

    private Connection connection(WebSocketSession session) {
        return (Connection) session.getAttributes().get("device");
    }

    /** 将已建立的会话关联到设备连接。 */
    @Override
    public void afterConnectionEstablished(WebSocketSession session) {
        var device = connection(session);
        synchronized (device) {
            session.setTextMessageSizeLimit(1024 * 1024);
            device.socket = session;
            device.lastPong = Instant.now();
            device.detail = new Detail(device.id, device.lastPong, null, null, null);
        }
    }

    @Override
    protected void handleTextMessage(WebSocketSession session, TextMessage message) throws IOException {
        var device = connection(session);
        synchronized (device) {
            if (devices.online.get(device.id) != device) return;
            JsonNode frame;
            try {
                frame = json.readTree(message.getPayload());
            } catch (RuntimeException invalid) {
                session.sendMessage(new TextMessage(json.writeValueAsString(rejected("INVALID_SNAPSHOT"))));
                return;
            }
            // 资源确认不能被当成新快照，否则会不断触发下发。
            if ("resourceAck".equals(frame.path("type").asString(""))) {
                acknowledge(device, frame);
                return;
            }
            var reply = save(device, frame);
            session.sendMessage(new TextMessage(json.writeValueAsString(reply)));
            if ("accepted".equals(reply.get("status"))) push(device);
        }
    }

    private Map<String, String> save(Connection device, JsonNode report) {
        JsonNode capabilities;
        try {
            var error = Reports.validate(device.id, report);
            if (error != null) return rejected(error);
            capabilities = report.get("capabilities");
        } catch (RuntimeException invalid) {
            return rejected("INVALID_SNAPSHOT");
        }
        var time = Instant.now().truncatedTo(ChronoUnit.MICROS);
        try {
            snapshots.save(new DeviceSnapshot(device.id, capabilities.toString(), time));
        } catch (RuntimeException failure) {
            return rejected("SAVE_FAILED");
        }
        device.detail = new Detail(device.id, device.detail.connectedAt(), time, "1.0", capabilities);
        return Map.of("status", "accepted", "reportedAt", time.toString());
    }

    /** 仅在数据库提交成功后通知相关设备，已离线设备由重连流程恢复。 */
    @TransactionalEventListener
    public void changed(ResourceService.Changed event) {
        for (String id : event.clients()) {
            var device = devices.online.get(id);
            if (device == null) continue;
            synchronized (device) {
                if (devices.online.get(id) == device && device.detail != null && device.detail.reportedAt() != null) {
                    push(device);
                }
            }
        }
    }

    private void push(Connection device) {
        device.status = "待确认";
        // 同一连接只允许一份列表在途，合并期间的所有变更。
        if (device.pending != null) {
            device.dirty = true;
            return;
        }
        try {
            var list = resources.effective(device.id, device.detail.capabilities());
            var message = Map.of("type", "resourceList", "clientId", device.id,
                    "formatVersion", "1.0", "revision", ++device.revision, "resources", list);
            device.pending = Instant.now();
            device.socket.sendMessage(new TextMessage(json.writeValueAsString(message)));
        } catch (IOException | RuntimeException failure) {
            // 无法完成撤权时断开连接，客户端将清空本地授权。
            disconnect(device);
        }
    }

    private void acknowledge(Connection device, JsonNode ack) {
        if (device.pending == null || !device.id.equals(ack.path("clientId").asString(""))
                || !ack.path("revision").isIntegralNumber() || ack.path("revision").asLong() != device.revision) return;
        String status = ack.path("status").asString("");
        if (!"applied".equals(status) && !"rejected".equals(status)) return;
        device.pending = null;
        if (device.dirty) {
            device.dirty = false;
            push(device);
        } else {
            device.status = "applied".equals(status) ? "已生效" : "下发失败 · " + ack.path("message").asString("设备拒绝");
        }
    }

    @Scheduled(fixedRate = 1000)
    void expirePending() {
        for (var device : devices.online.values()) {
            synchronized (device) {
                if (device.pending != null && !device.pending.plusSeconds(15).isAfter(Instant.now())) disconnect(device);
            }
        }
    }

    private void disconnect(Connection device) {
        devices.online.remove(device.id, device);
        try {
            device.socket.close();
        } catch (IOException ignored) {
            // 连接已从在线目录移除。
        }
    }

    private Map<String, String> rejected(String code) {
        String message = switch (code) {
            case "CLIENT_ID_MISMATCH" -> "clientId does not match connection";
            case "UNSUPPORTED_VERSION" -> "Expected formatVersion 1.0";
            case "SAVE_FAILED" -> "Could not store snapshot";
            default -> "Invalid capability snapshot";
        };
        return Map.of("status", "rejected", "code", code, "message", message);
    }

    @Override
    protected void handlePongMessage(WebSocketSession session, PongMessage message) {
        var device = connection(session);
        synchronized (device) {
            device.lastPong = Instant.now();
        }
    }

    @Scheduled(fixedRate = 30000)
    void heartbeat() {
        for (var device : devices.online.values()) {
            synchronized (device) {
                if (device.socket == null) continue;
                try {
                    if (device.lastPong.plusSeconds(60).isAfter(Instant.now())) {
                        device.socket.sendMessage(new PingMessage());
                        continue;
                    }
                } catch (IOException | IllegalStateException ignored) {
                    // 心跳发送失败，移除该连接。
                }
                disconnect(device);
            }
        }
    }

    /** 连接关闭时移除对应的在线记录。 */
    @Override
    public void afterConnectionClosed(WebSocketSession session, CloseStatus status) {
        var device = connection(session);
        synchronized (device) {
            devices.online.remove(device.id, device);
        }
    }
}
