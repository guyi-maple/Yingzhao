package cc.guyimaple.yingzhao;

import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;

import tools.jackson.databind.JsonNode;

/** Request-local view of the complete manual. Only selected excerpts leave the server. */
final class HelpIndex {
    record Task(String name, String description, List<String> keywords) {
        static List<Task> from(JsonNode items) {
            var tasks = new LinkedHashMap<String, Task>();
            for (var item : items) {
                String name = item.path("name").asString("");
                if (!name.matches("[A-Za-z][A-Za-z0-9_]{0,63}")) continue;
                var terms = new LinkedHashSet<String>();
                for (var keyword : item.path("keywords")) {
                    String term = keyword.asString("").strip();
                    if (!term.isEmpty() && term.length() <= 100) terms.add(term);
                    if (terms.size() == 4) break;
                }
                tasks.putIfAbsent(name, new Task(name, head(item.path("description").asString(""), 300),
                        List.copyOf(terms)));
            }
            return new ArrayList<>(tasks.values());
        }
    }

    private final Set<String> pages = new LinkedHashSet<>();
    private final Map<String, String> byPath = new LinkedHashMap<>();
    private final Set<String> paths = new LinkedHashSet<>();
    private final Set<String> options = new LinkedHashSet<>();
    private final String root;
    private int length;

    HelpIndex(List<ToolsController.Page> help) {
        root = help.stream().filter(p -> p.path().isEmpty()).findFirst().orElse(help.getFirst()).text();
        for (var page : help) {
            String path = String.join(" ", page.path());
            String text = "[" + path + "]\n" + page.text() + "\n";
            if (!pages.add(text)) continue;
            length += text.length();
            if (!path.isEmpty()) {
                paths.add(head(path, 80) + " " + head(page.text().strip(), 60).split("\n", 2)[0]);
                byPath.putIfAbsent(path, text);
                byPath.putIfAbsent(page.path().getLast(), text);
            }
            var matcher = CatalogBuilder.OPTION.matcher(page.text());
            while (matcher.find()) {
                if (matcher.end() - matcher.start() <= 128) options.add(matcher.group());
            }
        }
    }

    private static String head(String text, int limit) {
        return text.substring(0, Math.min(text.length(), limit));
    }

    Set<String> options() {
        return options;
    }

    boolean small() {
        return length <= 16000;
    }

    private static String sample(Set<String> entries, int limit) {
        var lines = List.copyOf(entries);
        for (int stride = 1; ; stride *= 2) {
            var result = new StringBuilder();
            for (int i = 0; i < lines.size() - 1; i += stride) {
                result.append(lines.get(i)).append('\n');
            }
            if (!lines.isEmpty()) result.append(lines.getLast());
            if (result.length() <= limit) return result.toString();
        }
    }

    String overview() {
        if (small()) return String.join("", pages);
        return head(root, 6000) + "\n命令目录\n" + sample(paths, 10000)
                + "\n选项\n" + sample(options, 7900);
    }

    String context(List<Task> batch) {
        var text = new StringBuilder(head(root, 3000));
        var excerpts = new LinkedHashSet<String>();
        for (var task : batch) {
            text.append("\n目标 ").append(task.name()).append(' ').append(task.description())
                    .append(' ').append(task.keywords());
            for (String term : task.keywords()) {
                if (byPath.containsKey(term)) {
                    excerpts.add(head(byPath.get(term), 1400));
                    continue;
                }
                for (String page : pages) {
                    int pos = page.indexOf(term);
                    if (pos < 0) continue;
                    int start = Math.max(0, pos - 200);
                    excerpts.add(page.substring(start, Math.min(page.length(), pos + 1200)));
                    break;
                }
            }
        }
        return text + "\n相关帮助\n" + String.join("\n", excerpts);
    }
}
