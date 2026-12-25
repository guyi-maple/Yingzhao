package cc.guyimaple.yingzhao.resource.domain;

import tools.jackson.databind.JsonNode;

import java.util.HashSet;
import java.util.Map;

/** 校验内置协议的单次打开结果，兼容 MCP 的两种返回结构。 */
public final class OpenResults {
    private static final Map<String, Map<String, String>> FIELDS = Map.of(
            "http", Map.of("status","integer","headers","object","body","string","base64","boolean"),
            "cli", Map.of("stdout", "string", "stderr", "string", "exitCode", "integer"),
            "port-forward", Map.of("sessionId", "string", "ip", "string", "port", "integer"));

    private OpenResults() {}

    /** 判断资源是否必须在打开时返回业务结果。 */
    public static boolean direct(String protocol) {
        return "mcp".equals(protocol) || FIELDS.containsKey(protocol);
    }

    /** 检查结果必填字段及其类型，禁止同时声明旧版读写操作。 */
    public static boolean supports(JsonNode capability) {
        String protocol = capability.path("protocolId").asString("");
        var schema = capability.path("open").path("resultSchema");
        if (!"object".equals(schema.path("type").asString(""))
                || !capability.path("input").isEmpty() || !capability.path("output").isEmpty()) return false;
        if ("mcp".equals(protocol)) {
            // 必须同时描述工具目录和工具执行结果，分支顺序不影响匹配。
            var branches = schema.path("oneOf");
            if (!branches.isArray() || branches.size() != 2) return false;
            boolean list = false;
            boolean call = false;
            for (var branch : branches) {
                list |= matches(branch, Map.of("tools", "array"));
                call |= matches(branch, Map.of("content", "array"))
                        && "boolean".equals(branch.path("properties").path("isError").path("type").asString(""));
            }
            return list && call;
        }
        return FIELDS.containsKey(protocol) && matches(schema, FIELDS.get(protocol));
    }

    private static boolean matches(JsonNode schema, Map<String,String> expected) {
        var required = new HashSet<String>();
        for (var field : schema.path("required")) required.add(field.asString(""));
        return required.equals(expected.keySet()) && expected.entrySet().stream().allMatch(entry ->
                entry.getValue().equals(schema.path("properties").path(entry.getKey()).path("type").asString("")));
    }
}
