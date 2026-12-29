package cc.guyimaple.yingzhao;

import java.util.HashMap;
import java.util.List;
import java.util.Map;
import java.util.Optional;
import java.util.regex.Pattern;

import org.springframework.http.HttpStatus;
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
    private final CliRules rules;
    private final ObjectMapper mapper;

    ToolsController(CliRules rules, ObjectMapper mapper) {
        this.rules = rules;
        this.mapper = mapper;
    }

    record Program(String program) {}
    record Page(List<String> path, List<String> args, String text) {}
    record Report(String program, String version, List<Page> help) {}
    record Catalog(String program, String version, List<JsonNode> tools, Map<String, JsonNode> bindings) {}

    private Optional<JsonNode> lookup(String program) {
        if (program == null || program.isBlank()) {
            throw new ResponseStatusException(HttpStatus.BAD_REQUEST, "Missing program");
        }
        return rules.findById(program).map(rule -> mapper.readTree(rule.definition()));
    }

    @PostMapping("/profile")
    JsonNode profile(@RequestBody Program request) {
        return lookup(request.program()).map(rule -> rule.get("profile")).orElseGet(mapper::createObjectNode);
    }

    @PostMapping("/generate")
    Catalog generate(@RequestBody Report report) {
        if (report.version() == null || report.version().isBlank()
                || report.help() == null || report.help().isEmpty()) {
            throw new ResponseStatusException(HttpStatus.BAD_REQUEST, "Invalid help report");
        }
        var pages = new HashMap<List<String>, String>();
        for (var page : report.help()) {
            if (page == null || page.path() == null || page.text() == null) {
                throw new ResponseStatusException(HttpStatus.BAD_REQUEST, "Invalid help page");
            }
            pages.put(page.path(), page.text());
        }
        var matched = lookup(report.program()).filter(rule -> matches(rule, pages));
        if (matched.isEmpty()) {
            return new Catalog(report.program(), report.version(), List.of(), Map.of());
        }
        var rule = matched.get();
        var tool = rule.get("tool");
        return new Catalog(report.program(), report.version(), List.of(tool),
                Map.of(tool.get("name").asString(), rule.get("binding")));
    }

    private boolean matches(JsonNode rule, Map<List<String>, String> pages) {
        var requirements = rule.path("requires");
        if (!requirements.isArray() || requirements.isEmpty()) {
            return false;
        }
        for (var requirement : requirements) {
            var path = requirement.get("path").valueStream().map(JsonNode::asString).toList();
            var pattern = Pattern.compile(requirement.get("pattern").asString(), Pattern.MULTILINE);
            if (!pattern.matcher(pages.getOrDefault(path, "")).find()) {
                return false;
            }
        }
        return true;
    }
}
