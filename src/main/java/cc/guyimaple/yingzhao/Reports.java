package cc.guyimaple.yingzhao;

import cc.guyimaple.yingzhao.resource.domain.OpenResults;
import com.networknt.schema.Schema;
import com.networknt.schema.SchemaLocation;
import com.networknt.schema.SchemaRegistry;
import com.networknt.schema.dialect.Dialects;
import tools.jackson.databind.JsonNode;

import java.util.HashSet;
import java.util.List;

/** 校验设备身份和快照中所有操作及结果的结构。 */
final class Reports {
    private static final Schema META = SchemaRegistry.withDialect(Dialects.getDraft202012())
            .getSchema(SchemaLocation.of("https://json-schema.org/draft/2020-12/schema"));

    static String validate(String id, JsonNode report) {
        if (!text(report, "clientId") || !text(report, "formatVersion")) return "INVALID_SNAPSHOT";
        if (!id.equals(report.get("clientId").asString())) return "CLIENT_ID_MISMATCH";
        if (!"1.0".equals(report.get("formatVersion").asString())) return "UNSUPPORTED_VERSION";
        var capabilities = report.path("capabilities");
        if (!capabilities.isArray()) return "INVALID_SNAPSHOT";
        var ids = new HashSet<String>();
        for (var cap : capabilities) {
            if (!text(cap, "protocolId") || !ids.add(cap.get("protocolId").asString())
                    || !text(cap, "name") || !params(cap.path("open")) || !params(cap.path("close"))
                    || !operations(cap.path("input"), true) || !operations(cap.path("output"), false)
                    || !validOpenResult(cap)) {
                return "INVALID_SNAPSHOT";
            }
        }
        return null;
    }

    private static boolean validOpenResult(JsonNode cap) {
        var result = cap.get("open").get("resultSchema");
        // 保留旧设备的能力展示，绑定时单独检查其是否支持直接返回。
        if (result == null) return !cap.get("input").isEmpty() || !cap.get("output").isEmpty();
        return schema(result) && OpenResults.supports(cap);
    }

    private static boolean operations(JsonNode list, boolean input) {
        if (!list.isArray()) return false;
        var names = new HashSet<String>();
        String result = input ? "messageSchema" : "resultSchema";
        for (var op : list) {
            if (!text(op, "operation") || !names.add(op.get("operation").asString()) || !params(op)
                    || (op.has("description") && !op.get("description").isString())
                    || op.has(input ? "resultSchema" : "messageSchema")
                    || (op.has(result) && !schema(op.get(result)))) return false;
        }
        return true;
    }

    private static boolean text(JsonNode node, String key) {
        return node.path(key).isString() && !node.get(key).asString().isBlank();
    }

    private static boolean params(JsonNode node) {
        var value = node.path("paramsSchema");
        return "object".equals(value.path("type").asString("")) && schema(value);
    }

    private static boolean schema(JsonNode value) {
        if (!value.isObject() || !META.validate(value).isEmpty()) return false;
        for (var key : List.of("$ref", "$dynamicRef")) {
            for (var ref : value.findValues(key)) {
                if (!ref.asString("").startsWith("#")) return false;
            }
        }
        return true;
    }
}
