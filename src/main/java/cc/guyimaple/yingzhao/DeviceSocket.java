package cc.guyimaple.yingzhao;

import cc.guyimaple.yingzhao.Devices.Connection;
import cc.guyimaple.yingzhao.Devices.Detail;
import cc.guyimaple.yingzhao.device.config.DeviceProperties;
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
class DeviceSocket extends TextWebSocketHandler implements WebSocketConfigurer, HandshakeInterceptor {
    private final Devices devices;
    private final Snapshots snapshots;
    private final ObjectMapper json;
    private final Map<String, String> tokens;

    DeviceSocket(Devices devices, Snapshots snapshots, ObjectMapper json, DeviceProperties properties) {
        this.devices = devices;
        this.snapshots = snapshots;
        this.json = json;
        this.tokens = properties.getTokens();
    }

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
        String token = tokens.get(id);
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
            var reply = save(device, message.getPayload());
            session.sendMessage(new TextMessage(json.writeValueAsString(reply)));
        }
    }

    private Map<String, String> save(Connection device, String payload) {
        JsonNode capabilities;
        try {
            var report = json.readTree(payload);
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
                    // A failed ping ends this connection.
                }
                devices.online.remove(device.id, device);
                try {
                    device.socket.close();
                } catch (IOException ignored) {}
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
