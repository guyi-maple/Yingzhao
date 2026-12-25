package cc.guyimaple.yingzhao;

import org.springframework.http.HttpStatus;
import org.springframework.web.bind.annotation.*;
import org.springframework.web.server.ResponseStatusException;
import org.springframework.web.socket.WebSocketSession;
import tools.jackson.databind.JsonNode;

import java.time.Instant;
import java.util.Comparator;
import java.util.List;
import java.util.Objects;
import java.util.concurrent.ConcurrentHashMap;

@RestController
@RequestMapping("/api/devices")
class Devices {
    record Summary(String clientId, Instant connectedAt, Instant reportedAt, Integer capabilityCount) {}
    record Detail(String clientId, Instant connectedAt, Instant reportedAt, String formatVersion, JsonNode capabilities) {}

    // A fresh connection never inherits the previous connection's report.
    static class Connection {
        final String id;
        WebSocketSession socket;
        Instant lastPong;
        volatile Detail detail;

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
