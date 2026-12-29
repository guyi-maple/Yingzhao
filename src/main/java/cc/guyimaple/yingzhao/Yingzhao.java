package cc.guyimaple.yingzhao;

import org.springframework.beans.factory.InitializingBean;
import org.springframework.boot.SpringApplication;
import org.springframework.boot.autoconfigure.SpringBootApplication;
import org.springframework.context.annotation.Bean;
import org.springframework.core.io.ClassPathResource;
import tools.jackson.databind.ObjectMapper;

@SpringBootApplication
public class Yingzhao {
    public static void main(String[] args) {
        SpringApplication.run(Yingzhao.class, args);
    }

    @Bean
    InitializingBean initializeRules(CliRules rules, ObjectMapper mapper) {
        return () -> {
            var defaults = mapper.readTree(new ClassPathResource("rules.json").getContentAsByteArray());
            for (var entry : defaults.properties()) {
                if (!rules.existsById(entry.getKey())) {
                    rules.save(new CliRule(entry.getKey(), entry.getValue().toString()));
                }
            }
        };
    }
}
