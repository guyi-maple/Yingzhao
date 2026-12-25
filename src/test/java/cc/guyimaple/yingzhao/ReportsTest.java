package cc.guyimaple.yingzhao;

import org.junit.jupiter.api.Test;
import tools.jackson.databind.json.JsonMapper;

import static org.junit.jupiter.api.Assertions.*;

/** 校验快照和各类能力的返回契约。 */
class ReportsTest {
    private final JsonMapper json = JsonMapper.builder().build();

    @Test
    void validatesIdentityVersionAndEmptyReport() {
        var report = json.readTree("""
                {"clientId":"edge-01","formatVersion":"1.0","capabilities":[]}
                """);
        assertNull(Reports.validate("edge-01", report));
        assertEquals("CLIENT_ID_MISMATCH", Reports.validate("edge-02", report));
        assertEquals("UNSUPPORTED_VERSION", Reports.validate("edge-01", json.readTree(
                report.toString().replace("1.0", "2.0"))));
    }

    @Test
    void validatesInputOnlyAndRejectsInvalidSchemasAndDuplicates() {
        String cap = """
                {"protocolId":"port-forward","name":"TCP",
                 "open":{"paramsSchema":{"type":"object"}},"close":{"paramsSchema":{"type":"object"}},
                 "input":[{"operation":"address","paramsSchema":{"type":"object"},
                 "messageSchema":{"type":"object"}}],"output":[]}
                """;
        String report = """
                {"clientId":"edge","formatVersion":"1.0","capabilities":[%s]}
                """;
        assertNull(Reports.validate("edge", json.readTree(report.formatted(cap))));
        for (String invalid : new String[]{cap + "," + cap, cap.replace("object", "bad"),
                cap.replace("\"messageSchema\":{\"type\":\"object\"}", "\"messageSchema\":{\"type\":\"bad\"}"),
                cap.replace("\"input\"", "\"outputOnly\"")}) {
            assertEquals("INVALID_SNAPSHOT", Reports.validate("edge", json.readTree(report.formatted(invalid))));
        }
    }

    @Test
    void onlyDeclaredDirectResultsCanOmitBothDirections() {
        String report = """
                {"clientId":"edge","formatVersion":"1.0","capabilities":[
                  {"protocolId":"port-forward","name":"Forward","input":[],"output":[],
                   "open":{"paramsSchema":{"type":"object"},"resultSchema":{"type":"object",
                    "properties":{"ip":{"type":"string"},"port":{"type":"integer"},"sessionId":{"type":"string"}},
                    "required":["ip","port","sessionId"]}},
                   "close":{"paramsSchema":{"type":"object"}}}]}
                """;
        assertNull(Reports.validate("edge", json.readTree(report)));
        for (String invalid : new String[]{report.replace("resultSchema","messageSchema"),
                report.replace("integer","string"), report.replace("port-forward","cli"),
                report.replace("port-forward","acme.test"), report.replace("sessionId","other")}) {
            assertEquals("INVALID_SNAPSHOT", Reports.validate("edge", json.readTree(invalid)));
        }
    }
}
