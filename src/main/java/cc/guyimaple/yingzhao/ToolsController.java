package cc.guyimaple.yingzhao;

import java.util.List;
import java.util.Map;
import java.util.Optional;
import java.util.concurrent.ConcurrentHashMap;

import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

import org.springframework.http.HttpStatus;
import org.springframework.http.ResponseEntity;
import org.springframework.web.bind.annotation.ExceptionHandler;
import org.springframework.jdbc.core.simple.JdbcClient;
import org.springframework.transaction.annotation.Transactional;
import org.springframework.web.bind.annotation.PostMapping;
import org.springframework.web.bind.annotation.RequestBody;
import org.springframework.web.bind.annotation.RequestMapping;
import org.springframework.web.bind.annotation.RestController;
import org.springframework.web.server.ResponseStatusException;
import tools.jackson.databind.JsonNode;
import tools.jackson.databind.ObjectMapper;

@RestController
@RequestMapping("/tools")
class ToolsController {
    record Page(List<String> path, List<String> args, String text) {}
    record Report(String program, String version, List<Page> help, Boolean regenerate) {}

    private static final Logger log = LoggerFactory.getLogger(ToolsController.class);
    private final Map<CliDefinition.Key, String> running = new ConcurrentHashMap<>();
    private final Definitions definitions;
    private final JdbcClient jdbc;
    private final ObjectMapper mapper;
    private final CloudModel model;

    ToolsController(Definitions definitions, JdbcClient jdbc, ObjectMapper mapper, CloudModel model) {
        this.definitions = definitions;
        this.jdbc = jdbc;
        this.mapper = mapper;
        this.model = model;
    }

    private CliDefinition.Key key(Report report) {
        if (report.program() == null || !report.program().matches("[A-Za-z0-9_][A-Za-z0-9_+.-]{0,127}")
                || report.version() == null || report.version().isBlank() || report.version().length() > 512) {
            throw new ResponseStatusException(HttpStatus.BAD_REQUEST, "Invalid program or version");
        }
        return new CliDefinition.Key(report.program(), report.version());
    }

    private Optional<JsonNode> cached(CliDefinition.Key key) {
        return definitions.findById(key).map(row -> mapper.readTree(row.catalog()))
                .filter(catalog -> catalog.path("format").asInt(0) == 2);
    }

    @ExceptionHandler(ResponseStatusException.class)
    ResponseEntity<Map<String, String>> error(ResponseStatusException error) {
        return ResponseEntity.status(error.getStatusCode()).body(Map.of("detail", error.getReason()));
    }

    @PostMapping("/lookup")
    JsonNode lookup(@RequestBody Report request) {
        return cached(key(request)).orElseGet(() -> mapper.createObjectNode().put("miss", true));
    }

    @PostMapping("/progress")
    Map<String, String> progress(@RequestBody Report request) {
        return Map.of("stage", running.getOrDefault(key(request), ""));
    }

    @PostMapping("/generate")
    @Transactional
    public JsonNode generate(@RequestBody Report report) {
        var key = key(report);
        if (report.help() == null || report.help().isEmpty() || report.help().stream().anyMatch(
                p -> p == null || p.path() == null || p.text() == null || p.text().isBlank())) {
            throw new ResponseStatusException(HttpStatus.BAD_REQUEST, "Incomplete help report");
        }
        // Serialize first generation for this key across platform instances until commit.
        jdbc.sql("select pg_advisory_xact_lock(hashtextextended(?, 0))")
                .param(key.program() + ":" + key.version()).query((rs, n) -> true).single();
        if (!Boolean.TRUE.equals(report.regenerate())) {
            var existing = cached(key);
            if (existing.isPresent()) return existing.get();
        }
        long start = System.nanoTime();
        try {
            var catalog = model.generate(report, stage -> {
                running.put(key, stage);
                log.info("{} {}，耗时 {} 秒", key.program(), stage, elapsed(start));
            });
            definitions.save(new CliDefinition(key, catalog.toString()));
            log.info("{} 生成完成，有效工具 {}，耗时 {} 秒", key.program(), catalog.path("tools").size(), elapsed(start));
            return catalog;
        } catch (RuntimeException e) {
            log.warn("{} 生成失败，耗时 {} 秒", key.program(), elapsed(start));
            throw e;
        } finally {
            running.remove(key);
        }
    }

    private long elapsed(long start) {
        return (System.nanoTime() - start) / 1_000_000_000;
    }
}
