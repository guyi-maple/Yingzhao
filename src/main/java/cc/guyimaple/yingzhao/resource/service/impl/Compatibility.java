package cc.guyimaple.yingzhao.resource.service.impl;

import cc.guyimaple.yingzhao.resource.domain.OpenResults;
import cc.guyimaple.yingzhao.resource.domain.dto.Definition;
import com.networknt.schema.SchemaRegistry;
import com.networknt.schema.dialect.Dialects;
import tools.jackson.databind.JsonNode;
import tools.jackson.databind.node.JsonNodeFactory;
import tools.jackson.databind.node.ObjectNode;

import java.net.URI;
import java.util.HashSet;
import java.util.List;
import java.util.Locale;
import java.util.Set;

/** 新增绑定、展示候选设备和实际下发复用同一套校验。 */
final class Compatibility {
    private static final SchemaRegistry SCHEMAS = SchemaRegistry.withDialect(Dialects.getDraft202012());

    private static final Set<String> TARGET_FIELDS = Set.of("host", "port", "url", "baseurl", "path",
            "method", "program", "command", "address", "endpoint");

    static String reason(Definition d, JsonNode capabilities) {
        if (capabilities == null) return "等待首次上报";
        for (var cap : capabilities) {
            if (!d.protocolId().equals(cap.path("protocolId").asString(""))) continue;
            try {
                return check(d, cap);
            } catch (RuntimeException invalid) {
                return "无法校验能力参数";
            }
        }
        return "缺少协议 " + d.protocolId();
    }

    private static String check(Definition d, JsonNode cap) {
        if (OpenResults.direct(d.protocolId())) {
            if (!OpenResults.supports(cap)) return "请升级设备以支持直接返回结果";
            if (!d.operations().isEmpty()) return "直接返回的资源不允许配置额外操作";
        }
        var open = cap.path("open").path("paramsSchema");
        if ("cli".equals(d.protocolId())) {
            // 旧版程序别名不能当成设备上的可执行文件名。
            if (!"array".equals(open.path("properties").path("argv").path("type").asString(""))) {
                return "请升级设备客户端以支持 CLI 命令";
            }
            var reason = commandError(d.openParams());
            if (reason != null) return reason;
        }
        if ("http".equals(d.protocolId()) || "mcp".equals(d.protocolId())) {
            var reason = requestError(d.openParams(), "http".equals(d.protocolId()));
            if (reason != null) return reason;
        }
        if (!valid(open, d.openParams())) return "打开参数不兼容";
        if (!valid(cap.path("close").path("paramsSchema"), JsonNodeFactory.instance.objectNode())) {
            return "不支持空参数关闭";
        }
        var seen = new HashSet<List<String>>();
        for (var rule : d.operations()) {
            String direction = rule.path("direction").asString("");
            String name = rule.path("name").asString("");
            var fixed = rule.path("fixed");
            if (!Set.of("input","output").contains(direction) || !rule.path("name").isString() || name.isBlank()
                    || !fixed.isObject() || !rule.path("allowedParams").isArray()) return "操作定义无效";
            if (!seen.add(List.of(direction, name))) return "操作重复";
            ObjectNode schema = null;
            for (var op : cap.path(direction)) {
                if (name.equals(op.path("operation").asString(""))) {
                    schema = (ObjectNode) op.get("paramsSchema").deepCopy();
                    break;
                }
            }
            if (schema == null) return "缺少操作 " + name;
            var allowed = new HashSet<String>();
            for (var field : rule.get("allowedParams")) {
                String key = field.asString("");
                if (!field.isString() || fixed.has(key) || !allowed.add(key) || !schema.path("properties").has(key)
                        || (d.protocolId().contains(".") && TARGET_FIELDS.contains(key.toLowerCase(Locale.ROOT)))) return "不允许动态参数 " + key;
            }
            // 动态必填项在调用时校验，其余字段必须由固定值满足。
            var required = schema.path("required");
            var remaining = schema.putArray("required");
            for (var field : required) if (!allowed.contains(field.asString())) remaining.add(field);
            if (!valid(schema, fixed)) return name + " 固定参数不兼容";
        }
        return null;
    }

    private static String requestError(JsonNode params, boolean http) {
        // 目标必须由管理员完整指定，不允许从动态参数补全。
        URI url;
        try {
            url = URI.create(params.path(http ? "baseUrl" : "url").asString(""));
        } catch (IllegalArgumentException invalid) {
            return "服务地址无效";
        }
        if (url.getHost() == null || !("http".equals(url.getScheme()) || "https".equals(url.getScheme()))
                || url.getUserInfo() != null || url.getFragment() != null || (http && url.getQuery() != null)) {
            return "请填写有效的 HTTP 或 HTTPS 服务地址";
        }
        var allowed = params.path("allowedParams");
        String field = http ? "body" : "arguments";
        if (!allowed.isArray() || allowed.size() > 1 || (!allowed.isEmpty()
                && (!field.equals(allowed.path(0).asString("")) || params.has(field)))) {
            return "请检查调用时填写的参数，不能覆盖固定值";
        }
        if (http) {
            for (String header : params.path("headers").propertyNames()) {
                if (Set.of("authorization", "proxy-authorization", "cookie", "x-api-key")
                        .contains(header.toLowerCase(Locale.ROOT))) return "资源不能保存认证请求头";
            }
            String path = params.path("path").asString("");
            if (params.path("method").asString("").isBlank() || !path.startsWith("/") || path.startsWith("//")) {
                return "必须固定 HTTP 方法和接口路径";
            }
        } else if ("listTools".equals(params.path("operation").asString(""))) {
            var names = params.path("toolNames");
            if (!allowed.isEmpty() || !names.isArray() || names.isEmpty() || params.has("arguments") || params.has("name")) {
                return "列举工具时仅允许指定可见工具列表";
            }
            var unique = new HashSet<String>();
            for (var name : names) {
                if (!name.isString() || name.asString().isBlank() || !unique.add(name.asString())) return "工具名不能为空或重复";
            }
        } else if (!"callTool".equals(params.path("operation").asString("")) || params.has("toolNames")
                || params.path("name").asString("").isBlank()) {
            return "请选择 MCP 动作并固定工具名";
        }
        return null;
    }

    private static String commandError(JsonNode params) {
        var argv = params.path("argv");
        if (params.size() != 1 || !argv.isArray() || argv.isEmpty()) return "请填写完整命令，旧版程序别名不可用";
        for (var arg : argv) {
            if (!arg.isString() || arg.asString().chars().anyMatch(c -> c == 0 || c == '\r' || c == '\n')) {
                return "命令参数必须是单行字符串";
            }
        }
        String name = argv.get(0).asString().replace('\\', '/');
        if (name.isBlank() || name.equals(".") || name.equals("..") ||
                (name.contains("/") && !name.startsWith("/") && !name.matches("^[A-Za-z]:/.*"))) {
            return "请使用程序名或绝对路径";
        }
        String base = name.substring(name.lastIndexOf('/') + 1).toLowerCase(Locale.ROOT).replaceFirst("\\.exe$", "");
        if (Set.of("sh","bash","dash","zsh","ksh","csh","tcsh","fish","cmd","powershell","pwsh").contains(base)) {
            return "不能直接开放 Shell 解释器";
        }
        return null;
    }

    private static boolean valid(JsonNode schema, JsonNode value) {
        return SCHEMAS.getSchema(schema).validate(value).isEmpty();
    }
}
