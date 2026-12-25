package cc.guyimaple.yingzhao;

import cc.guyimaple.yingzhao.device.config.DeviceProperties;
import org.junit.jupiter.api.Test;
import org.springframework.boot.context.properties.EnableConfigurationProperties;
import org.springframework.boot.env.YamlPropertySourceLoader;
import org.springframework.boot.test.context.runner.ApplicationContextRunner;
import org.springframework.core.io.ByteArrayResource;

import java.io.IOException;
import java.nio.charset.StandardCharsets;

import static org.assertj.core.api.Assertions.assertThat;

/** 验证设备令牌的默认值和按原始设备标识绑定的行为。 */
class DevicePropertiesTest {
    private final ApplicationContextRunner context = new ApplicationContextRunner()
            .withUserConfiguration(Binding.class, DeviceProperties.class);

    /** 启用与平台相同的配置属性绑定。 */
    @EnableConfigurationProperties
    static class Binding {}

    @Test
    void noTokensByDefault() {
        context.run(ctx -> assertThat(ctx.getBean(DeviceProperties.class).getTokens()).isEmpty());
    }

    @Test
    void bindsDistinctDeviceIds() throws IOException {
        String yaml = """
                yingzhao:
                  device:
                    tokens:
                      "[Edge_01]": "first"
                      "[edge-02]": "second"
                """;
        var resource = new ByteArrayResource(yaml.getBytes(StandardCharsets.UTF_8));
        var source = new YamlPropertySourceLoader().load("devices", resource).getFirst();
        context.withInitializer(ctx -> ctx.getEnvironment().getPropertySources().addFirst(source))
                .run(ctx -> assertThat(ctx.getBean(DeviceProperties.class).getTokens())
                        .containsEntry("Edge_01", "first")
                        .containsEntry("edge-02", "second"));
    }
}
