package cc.guyimaple.yingzhao;

import java.util.*;
import java.util.regex.Pattern;

import tools.jackson.databind.JsonNode;
import tools.jackson.databind.ObjectMapper;

/** Validate each untrusted proposal before expanding it into an MCP tool. */
final class CatalogBuilder {
    record Input(String type, String description, List<String> choices, String flag,
                 String mime, Double minimum, Double maximum) {}
    record Output(String name, String mime) {}
    record Tool(String name, String description, Map<String, Input> inputs, List<String> args, Output output) {}
    record Binding(List<String> files, Map<String, String> flags, List<String> args, Output output) {}

    static final Pattern OPTION = Pattern.compile("(?<!\\w)--?[a-zA-Z][\\w-]*");
    private static final String IDENT = "[A-Za-z][A-Za-z0-9_]{0,63}";
    private static final String WORD = "[A-Za-z0-9_][A-Za-z0-9_+.-]*";
    private static final String MIME = "[a-zA-Z0-9.+-]+/[a-zA-Z0-9.+-]+";
    private static final String SAFE_TEXT = "^[^\\s@/\\\\-][^/\\\\\\x00-\\x1f\\x7f]*$";
    private final Set<String> available;
    private final Set<String> used = new TreeSet<>();
    private final Map<String, Object> tools = new TreeMap<>();
    private final Map<String, Binding> bindings = new TreeMap<>();
    private final List<String> rejected = new ArrayList<>();
    private final ObjectMapper mapper;

    CatalogBuilder(ObjectMapper mapper, Set<String> available) {
        this.mapper = mapper;
        this.available = available;
    }

    private static Map<String, Object> object(Map<String, ?> fields) {
        return Map.of("type", "object", "properties", fields, "required", fields.keySet().stream().sorted().toList(),
                "additionalProperties", false);
    }

    private static Object fileRef(String mime) {
        var type = new HashMap<String, String>();
        type.put("type", "string");
        if (mime != null && !mime.equals("*/*")) {
            if (mime.matches("[a-zA-Z0-9.+-]+/[*]")) {
                type.put("pattern", "^" + mime.substring(0, mime.length()-1).replace(".", "[.]").replace("+", "[+]"));
            } else {
                require(mime.matches(MIME), "文件类型无效");
                type.put("const", mime);
            }
        }
        return object(Map.of("id", Map.of("type", "string", "pattern", "^[0-9a-f]{32}$"),
                "name", Map.of("type", "string"), "size", Map.of("type", "integer", "minimum", 0),
                "contentType", type,
                "location", object(Map.of("type", Map.of("const", "node"), "peerId", Map.of("const", "local")))));
    }

    private static void require(boolean valid, String message) {
        if (!valid) throw new IllegalArgumentException(message);
    }

    int size() {
        return tools.size();
    }

    boolean contains(String name) {
        return tools.containsKey(name);
    }

    void reject(String reason) {
        rejected.add(reason);
    }

    void add(JsonNode node) {
        String name = node.path("name").asString("");
        try {
            require(name.matches(IDENT) && !name.equals("import_file") && !tools.containsKey(name), "名称无效或重复");
            accept(mapper.treeToValue(node, Tool.class));
        } catch (RuntimeException error) {
            String reason = error.getClass() == IllegalArgumentException.class ? error.getMessage() : "字段缺失或类型错误";
            rejected.add((name.matches(IDENT) ? name : "?") + ": " + reason);
        }
    }

    private void accept(Tool tool) {
        require(!tool.description().isBlank(), "缺少描述");
        var fields = new TreeMap<String, Object>();
        var flags = new TreeMap<String, String>();
        var files = new ArrayList<String>();
        var options = new HashSet<String>();
        var remaining = new HashSet<String>();
        tool.inputs().forEach((key, input) -> {
            require(key.matches(IDENT) && !key.equals("output"), "输入名称无效");
            remaining.add("$" + key);
            var field = new HashMap<String, Object>();
            field.put("type", input.type());
            if (input.description() != null) field.put("description", input.description());
            switch (input.type()) {
                case "file" -> {
                    fields.put(key, fileRef(input.mime()));
                    files.add(key);
                    return;
                }
                case "integer", "number" -> {
                    if (input.minimum() != null) field.put("minimum", input.minimum());
                    if (input.maximum() != null) field.put("maximum", input.maximum());
                    require(input.minimum() == null || input.maximum() == null
                            || input.minimum() <= input.maximum(), "数值范围无效");
                }
                case "boolean" -> {
                    require(available.contains(input.flag()), "布尔开关缺少帮助依据");
                    options.add(input.flag());
                    flags.put(key, input.flag());
                }
                case "enum" -> {
                    require(!input.choices().isEmpty() && input.choices().stream().allMatch(x -> x.matches(WORD)),
                            "枚举值无效");
                    field.put("type", "string");
                    field.put("enum", input.choices().stream().distinct().toList());
                }
                case "string" -> {
                    field.put("minLength", 1);
                    field.put("maxLength", 512);
                    field.put("pattern", SAFE_TEXT);
                }
                default -> throw new IllegalArgumentException("不支持的输入类型");
            }
            fields.put(key, field);
        });
        if (tool.output() != null) {
            require(tool.output().name().matches(WORD) && !tool.output().name().equals("ref.json")
                    && tool.output().mime().matches(MIME), "文件输出无效");
            remaining.add("$output");
        }
        for (String arg : tool.args()) {
            if (remaining.remove(arg)) continue;
            if (available.contains(arg)) options.add(arg);
            else require(arg.matches(WORD + "(," + WORD + ")*"), "命令参数不安全或缺少帮助依据");
        }
        require(remaining.isEmpty(), "缺少参数引用");
        tools.put(tool.name(), Map.of("name", tool.name(), "description", tool.description(),
                "inputSchema", object(fields)));
        bindings.put(tool.name(), new Binding(files, flags, tool.args(), tool.output()));
        used.addAll(options);
    }

    JsonNode finish(ToolsController.Report report, String description) {
        require(!tools.isEmpty(), rejected.isEmpty() ? "没有可用工具" : rejected.getFirst());
        return mapper.valueToTree(Map.of("format", 2, "program", report.program(), "version", report.version(),
                "description", description, "tools", tools.values(), "bindings", bindings,
                "options", used, "rejected", rejected));
    }
}
