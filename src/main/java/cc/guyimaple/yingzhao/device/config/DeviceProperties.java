package cc.guyimaple.yingzhao.device.config;

import org.springframework.boot.context.properties.ConfigurationProperties;
import org.springframework.stereotype.Component;

import java.util.HashMap;
import java.util.Map;

/** 绑定设备握手凭据，默认不允许任何设备接入。 */
@Component
@ConfigurationProperties("yingzhao.device")
public class DeviceProperties {
    private final Map<String, String> tokens = new HashMap<>();

    /** 供 Spring 按设备标识绑定令牌，握手时按原始标识查询。 */
    public Map<String, String> getTokens() {
        return tokens;
    }
}
