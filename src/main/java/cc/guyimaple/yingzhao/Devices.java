package cc.guyimaple.yingzhao;

import cc.guyimaple.yingzhao.resource.service.Fleet;
import org.springframework.http.HttpStatus;
import org.springframework.web.bind.annotation.*;
import org.springframework.web.server.ResponseStatusException;
import org.springframework.web.socket.WebSocketSession;
import tools.jackson.databind.JsonNode;

import java.time.Instant;
import java.util.Comparator;
import java.util.HashMap;
import java.util.List;
import java.util.Map;
import java.util.Objects;
import java.util.concurrent.ConcurrentHashMap;

/** 查询当前连接及其已上报的通信能力。 */
@RestController
@RequestMapping("/api/devices")
class Devices implements Fleet {
    /** 在线设备列表的简要信息。 */
    record Summary(String clientId, Instant connectedAt, Instant reportedAt, Integer capabilityCount) {}
    /** 本次连接最近成功提交的能力快照。 */
    record Detail(String clientId, Instant connectedAt, Instant reportedAt, String formatVersion, JsonNode capabilities) {}

    /** 每次重新连接都从空快照和新的下发序号开始。 */
    static class Connection {
        final String id;
        WebSocketSession socket;
        Instant lastPong;
        volatile Detail detail;
        long revision;
        Instant pending;
        boolean dirty;
        volatile String status = "等待首次上报";

        Connection(String id) {
            this.id = id;
        }

        Summary summary() {
            var current = detail;
            if (current == null) return null;
            return new Summary(id, current.connectedAt(), current.reportedAt(),
                    current.capabilities() == null ? null : current.capabilities().size());
        }
    }

    final ConcurrentHashMap<String, Connection> online = new ConcurrentHashMap<>();

    /** 只向绑定服务提供本次连接成功接收的能力。 */
    @Override
    public Map<String, State> current() {
        var result = new HashMap<String, State>();
        online.forEach((id, device) -> {
            var detail = device.detail;
            if (detail != null) result.put(id, new State(detail.capabilities(), device.status));
        });
        return result;
    }

    @GetMapping
    List<Summary> list() {
        return online.values().stream().map(Connection::summary).filter(Objects::nonNull)
                .sorted(Comparator.comparing(Summary::clientId)).toList();
    }

    @GetMapping("/{clientId}")
    Detail detail(@PathVariable String clientId) {
        var device = online.get(clientId);
        if (device == null || device.detail == null) throw new ResponseStatusException(HttpStatus.NOT_FOUND);
        return device.detail;
    }
}
