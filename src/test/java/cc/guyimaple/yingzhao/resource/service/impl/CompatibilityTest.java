package cc.guyimaple.yingzhao.resource.service.impl;

import cc.guyimaple.yingzhao.resource.domain.dto.Definition;
import org.junit.jupiter.api.Test;
import tools.jackson.databind.json.JsonMapper;

import static org.junit.jupiter.api.Assertions.*;

/** 覆盖绑定和下发共用的协议、操作和参数校验。 */
class CompatibilityTest {
    private final JsonMapper json = JsonMapper.builder().build();
    private static final String CAPS = """
            [{"protocolId":"demo.order","open":{"paramsSchema":{"type":"object","required":["baseUrl"]}},
              "close":{"paramsSchema":{"type":"object"}},"input":[],
              "output":[{"operation":"request","paramsSchema":{"type":"object","required":["method","path","body"],
                "properties":{"method":{"const":"POST"},"path":{"type":"string"},"body":{"type":"string"}}}}]}]
            """;
    private static final String RULE = """
            [{"direction":"output","name":"request","fixed":{"method":"POST","path":"/order"},"allowedParams":["body"]}]
            """;

    private Definition definition(String rule) {
        return new Definition("order","下单","demo.order",json.readTree("{\"baseUrl\":\"https://example.org\"}"),json.readTree(rule));
    }

    @Test
    void acceptsOnlyMatchingCapabilityAndOperation() {
        var d = definition(RULE);
        assertNull(Compatibility.reason(d, json.readTree(CAPS)));
        assertNotNull(Compatibility.reason(d, null));
        for (String caps : new String[]{"[]", CAPS.replace("demo.order","tcp"), CAPS.replace("request","other"),
                CAPS.replace("baseUrl","another"), CAPS.replace("POST","GET")}) {
            assertNotNull(Compatibility.reason(d, json.readTree(caps)));
        }
    }

    @Test
    void rejectsTargetOverridesMissingFieldsAndDuplicateRules() {
        var cap = json.readTree(CAPS);
        for (String rule : new String[]{
                RULE.replace("body","path"), RULE.replace("body","unknown"),
                RULE.replace("\"body\"",""), RULE.replace("output","input"),
                RULE.trim().replace("}]", "},") + RULE.substring(1)}) {
            assertNotNull(Compatibility.reason(definition(rule), cap));
        }
    }

    @Test
    void validatesDirectRequestsAgainstClientSchemas() throws java.io.IOException {
        var protocols = json.readTree(java.nio.file.Files.readString(java.nio.file.Path.of("client/protocols.json")));
        for (var protocol : protocols) {
            String id = protocol.path("protocolId").asString();
            if (!id.equals("http") && !id.equals("mcp")) continue;
            var caps = json.createArrayNode();
            var cap = caps.addObject().put("protocolId", id);
            var open = cap.putObject("open");
            open.set("paramsSchema", protocol.get("openParams"));
            open.set("resultSchema", protocol.get("openResultSchema"));
            cap.putObject("close").putObject("paramsSchema").put("type", "object");
            cap.putArray("input");
            cap.putArray("output");
            String params = id.equals("http") ? """
                    {"baseUrl":"https://example.org","method":"POST","path":"/order","allowedParams":["body"]}
                    """ : """
                    {"url":"https://example.org","operation":"callTool","name":"order","allowedParams":["arguments"]}
                    """;
            var request = new Definition("order", "下单", id, json.readTree(params), json.readTree("[]"));
            assertNull(Compatibility.reason(request, caps));
            assertNotNull(Compatibility.reason(new Definition("order", "下单", id, request.openParams(), json.readTree(RULE)), caps));
            for (String bad : id.equals("http") ? new String[]{params.replace("/order", "//host"),
                    params.replace("body", "method"), params.replace("{", "{\"body\":\"fixed\","),
                    params.replace("{", "{\"headers\":{\"Authorization\":\"secret\"},")}
                    : new String[]{params.replace("arguments", "name"), params.replace("callTool", "listTools"),
                    params.replace("{", "{\"arguments\":{},")}) {
                assertNotNull(Compatibility.reason(new Definition("order", "下单", id, json.readTree(bad), request.operations()), caps));
            }
        }
    }

    @Test
    void requiresCurrentCliCapabilityAndFixedArguments() {
        var caps = json.readTree("""
                [{"protocolId":"cli","open":{"paramsSchema":{"type":"object","properties":{"argv":{"type":"array"}}},
                   "resultSchema":{"type":"object","properties":{"stdout":{"type":"string"},"stderr":{"type":"string"},
                   "exitCode":{"type":"integer"}},"required":["stdout","stderr","exitCode"]}},
                  "close":{"paramsSchema":{"type":"object"}},"input":[],"output":[]}]
                """);
        var d = new Definition("test", "Test", "cli", json.readTree("""
                {"argv":["echo","hello world",""]}
                """), json.readTree("[]"));
        assertNull(Compatibility.reason(d, caps));
        assertNotNull(Compatibility.reason(d, json.readTree(caps.toString().replace("argv", "program"))));
        assertNotNull(Compatibility.reason(d, json.readTree(caps.toString().replace("exitCode", "status"))));
        assertNotNull(Compatibility.reason(d, json.readTree(caps.toString().replace("resultSchema", "legacy"))));
        for (String invalid : new String[]{"{\"program\":\"echo\"}", "{\"argv\":[]}", "{\"argv\":[\" \"]}",
                "{\"argv\":[\"./echo\"]}", "{\"argv\":[\"echo\",1]}", "{\"argv\":[\"echo\",\"a\\nb\"]}",
                "{\"argv\":[\"/bin/sh\",\"-c\",\"echo\"]}"}) {
            var bad = new Definition("test", "Test", "cli", json.readTree(invalid), d.operations());
            assertNotNull(Compatibility.reason(bad, caps), invalid);
        }
    }
}
