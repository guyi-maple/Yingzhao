package cc.guyimaple.yingzhao;

import cc.guyimaple.yingzhao.device.config.DeviceProperties;
import cc.guyimaple.yingzhao.resource.service.ResourceService;
import org.junit.jupiter.api.Test;
import org.springframework.web.socket.TextMessage;
import org.springframework.web.socket.WebSocketSession;
import tools.jackson.databind.JsonNode;
import tools.jackson.databind.json.JsonMapper;

import java.lang.reflect.InvocationHandler;
import java.lang.reflect.Proxy;
import java.time.Instant;
import java.util.List;
import java.util.ArrayList;
import java.util.Map;
import java.util.Set;

import static org.junit.jupiter.api.Assertions.*;


/** 验证快照确认和资源确认互相独立，并且只认当前连接的在途序号。 */
class ResourceDeliveryTest {
    private final JsonMapper json = JsonMapper.builder().build();
    private final Devices devices = new Devices();
    private final Devices.Connection device = new Devices.Connection("edge");
    private final ArrayList<JsonNode> frames = new ArrayList<>();
    private boolean closed;
    private final WebSocketSession session = stub(WebSocketSession.class, (proxy, method, args) -> {
        switch (method.getName()) {
            case "getAttributes" -> { return Map.of("device", device); }
            case "sendMessage" -> frames.add(json.readTree(((TextMessage) args[0]).getPayload()));
            case "close" -> closed = true;
        }
        return null;
    });
    private final DeviceSocket socket = new DeviceSocket(
            stub(ResourceService.class, (proxy, method, args) -> List.of()), devices,
            stub(Snapshots.class, (proxy, method, args) -> args[0]), json, new DeviceProperties());

    private static <T> T stub(Class<T> type, InvocationHandler handler) {
        return type.cast(Proxy.newProxyInstance(type.getClassLoader(), new Class<?>[]{type}, handler));
    }

    ResourceDeliveryTest() throws Exception {
        devices.online.put("edge", device);
        socket.afterConnectionEstablished(session);
        socket.handleTextMessage(session, new TextMessage("""
                {"formatVersion":"1.0","clientId":"edge","capabilities":[]}
                """));
    }

    private void ack(String id, int revision, String status) throws Exception {
        socket.handleTextMessage(session, new TextMessage(json.writeValueAsString(Map.of(
                "type","resourceAck","clientId",id,"revision",revision,"status",status))));
    }

    @Test
    void coalescesChangesAndIgnoresStaleReplies() throws Exception {
        assertEquals("accepted", frames.getFirst().get("status").asString());
        assertEquals("resourceList", frames.getLast().get("type").asString());
        assertEquals("[]", frames.getLast().get("resources").toString());
        var event = new ResourceService.Changed(Set.of("edge"));
        socket.changed(event);
        socket.changed(event);
        ack("other", 1, "applied");
        assertEquals(2, frames.size());
        ack("edge", 1, "applied");
        assertEquals(3, frames.size());
        assertEquals(2, frames.getLast().get("revision").asInt());
        ack("edge", 1, "applied");
        assertEquals("待确认", device.status);
        ack("edge", 2, "rejected");
        assertTrue(device.status.startsWith("下发失败"));
        socket.changed(event);
        ack("edge", 3, "applied");
        assertEquals("已生效", device.status);
    }

    @Test
    void closesUnconfirmedConnection() throws Exception {
        device.pending = Instant.now().minusSeconds(16);
        socket.expirePending();
        assertFalse(devices.online.containsKey("edge"));
        assertTrue(closed);
    }
}
