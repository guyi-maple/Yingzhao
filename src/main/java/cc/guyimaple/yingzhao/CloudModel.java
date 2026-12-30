package cc.guyimaple.yingzhao;

import java.io.IOException;
import java.net.URI;
import java.net.http.HttpClient;
import java.net.http.HttpRequest;
import java.net.http.HttpResponse;
import java.time.Duration;
import java.util.List;
import java.util.Map;
import java.util.concurrent.*;
import java.util.function.Consumer;

import jakarta.annotation.PreDestroy;

import org.springframework.beans.factory.annotation.Value;
import org.springframework.core.io.ClassPathResource;
import org.springframework.http.HttpStatus;
import org.springframework.stereotype.Service;
import org.springframework.web.server.ResponseStatusException;
import tools.jackson.databind.JsonNode;
import tools.jackson.databind.ObjectMapper;

@Service
class CloudModel {
    private final HttpClient http = HttpClient.newBuilder().connectTimeout(Duration.ofSeconds(10)).build();
    private final ObjectMapper mapper;
    private static final int BATCH = 4;
    private final ExecutorService workers = Executors.newFixedThreadPool(3);

    @PreDestroy
    void stop() {
        workers.shutdownNow();
    }

    private final String discoveryPrompt;
    private final String generationPrompt;

    @Value("${YINGZHAO_MODEL_URL:}") private String url;
    @Value("${YINGZHAO_MODEL:}") private String model;
    @Value("${YINGZHAO_MODEL_KEY:}") private String token;

    CloudModel(ObjectMapper mapper) throws IOException {
        this.mapper = mapper;
        String common = resource("prompt.txt");
        discoveryPrompt = common + resource("discover.txt");
        generationPrompt = common + resource("generate.txt");
    }

    private static String resource(String name) throws IOException {
        return new ClassPathResource(name).getContentAsString(java.nio.charset.StandardCharsets.UTF_8);
    }

    private URI endpoint() {
        URI uri = URI.create(url.strip());
        return switch (uri.getPath()) {
            case "", "/" -> uri.resolve("/chat/completions");
            case "/v1", "/v1/" -> uri.resolve("/v1/chat/completions");
            default -> uri;
        };
    }

    JsonNode generate(ToolsController.Report report, Consumer<String> progress) {
        if (url.isBlank() || model.isBlank()) {
            throw new ResponseStatusException(HttpStatus.SERVICE_UNAVAILABLE, "平台未配置模型地址或模型名");
        }
        var help = new HelpIndex(report.help());
        var catalog = new CatalogBuilder(mapper, help.options());
        String title = report.program() + " " + report.version() + "\n";
        String overview = help.overview();
        progress.accept((help.small() ? "直接生成" : "发现能力") + "，帮助 " + report.help().size()
                + " 页，提交 " + overview.length() + " 字符");
        var first = await(workers.submit(() -> ask(help.small() ? generationPrompt : discoveryPrompt, title + overview)));
        if (help.small()) {
            for (var tool : tools(first)) catalog.add(tool);
        } else {
            if (!first.path("capabilities").isArray()) throw invalid();
            generateBatches(title, help, HelpIndex.Task.from(first.path("capabilities")), catalog, progress);
        }
        try {
            return catalog.finish(report, first.path("description").asString(report.program()));
        } catch (IllegalArgumentException e) {
            throw new ResponseStatusException(HttpStatus.BAD_GATEWAY, "工具定义校验失败，" + e.getMessage());
        }
    }

    private record Result(List<HelpIndex.Task> batch, JsonNode tools, String error) {}

    private void generateBatches(String title, HelpIndex help, List<HelpIndex.Task> tasks,
                                 CatalogBuilder catalog, Consumer<String> progress) {
        var results = new ExecutorCompletionService<Result>(workers);
        int total = (tasks.size() + BATCH - 1) / BATCH;
        String stage = "发现 " + tasks.size() + " 项能力，生成批次 ";
        progress.accept(stage + "0/" + total);
        for (int i = 0; i < tasks.size(); i += BATCH) {
            var batch = tasks.subList(i, Math.min(i + BATCH, tasks.size()));
            results.submit(() -> {
                try {
                    return new Result(batch, tools(ask(generationPrompt, title + help.context(batch))), null);
                } catch (ResponseStatusException e) {
                    return new Result(batch, null, e.getReason());
                }
            });
        }
        int failed = 0;
        for (int done = 1; done <= total; done++) {
            Result result;
            try {
                result = await(results.take());
            } catch (InterruptedException e) {
                throw interrupted();
            }
            var names = result.batch().stream().map(HelpIndex.Task::name).toList();
            if (result.error() != null) {
                catalog.reject(names + " " + result.error());
                failed++;
            } else {
                for (var tool : result.tools()) {
                    if (names.contains(tool.path("name").asString(""))) catalog.add(tool);
                    else catalog.reject("返回了批次外的工具");
                }
                for (String name : names) {
                    if (!catalog.contains(name)) catalog.reject(name + " 未生成有效定义");
                }
            }
            progress.accept(stage + done + "/" + total + "，有效工具 " + catalog.size() + "，失败批次 " + failed);
        }
    }

    private JsonNode tools(JsonNode reply) {
        if (!reply.path("tools").isArray()) throw invalid();
        return reply.path("tools");
    }

    private static <T> T await(Future<T> future) {
        try {
            return future.get();
        } catch (InterruptedException e) {
            throw interrupted();
        } catch (ExecutionException e) {
            if (e.getCause() instanceof RuntimeException cause) throw cause;
            throw new IllegalStateException(e.getCause());
        }
    }

    private static ResponseStatusException interrupted() {
        Thread.currentThread().interrupt();
        return new ResponseStatusException(HttpStatus.SERVICE_UNAVAILABLE, "模型请求中断");
    }

    private ResponseStatusException invalid() {
        return new ResponseStatusException(HttpStatus.BAD_GATEWAY, "无法解析模型返回的 JSON");
    }

    private JsonNode ask(String instructions, String context) {
        var body = Map.of("model", model, "messages", List.of(
                Map.of("role", "system", "content", instructions),
                Map.of("role", "user", "content", context)));
        var request = HttpRequest.newBuilder(endpoint()).timeout(Duration.ofSeconds(90))
                .header("Content-Type", "application/json")
                .POST(HttpRequest.BodyPublishers.ofString(mapper.writeValueAsString(body)));
        if (!token.isBlank()) request.header("Authorization", "Bearer " + token);
        HttpResponse<String> response;
        try {
            response = http.send(request.build(), HttpResponse.BodyHandlers.ofString());
        } catch (InterruptedException e) {
            throw interrupted();
        } catch (IOException e) {
            throw new ResponseStatusException(HttpStatus.BAD_GATEWAY,
                    "连接模型服务失败 (" + e.getClass().getSimpleName() + ")");
        }
        if (response.statusCode() != 200) {
            throw new ResponseStatusException(HttpStatus.BAD_GATEWAY,
                    "上游模型服务返回 HTTP " + response.statusCode());
        }
        try {
            String content = mapper.readTree(response.body()).at("/choices/0/message/content").asString().strip();
            JsonNode reply = mapper.readTree(content.replaceFirst("^```(?:json)?", "").replaceFirst("```$", ""));
            if (reply == null || !reply.isObject()) throw invalid();
            return reply;
        } catch (RuntimeException e) {
            throw invalid();
        }
    }
}
