package cc.guyimaple.yingzhao.resource.domain.dto;

import tools.jackson.databind.JsonNode;

/** 平台保存和设备接收的同一份资源定义。 */
public record Definition(String resourceId, String name, String protocolId, JsonNode openParams, JsonNode operations) {
    /** 日志仅显示标识，不输出具体服务配置。 */
    @Override
    public String toString() {
        return resourceId;
    }
}
