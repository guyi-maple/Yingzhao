package cc.guyimaple.yingzhao.resource.service;

import tools.jackson.databind.JsonNode;
import java.util.Map;

/** 提供本次连接的设备能力和下发状态。 */
public interface Fleet {
    /** 当前连接的只读视图，未成功上报时能力为空值。 */
    record State(JsonNode capabilities, String status) {}

    /** 获取在线设备，离线设备不能用于新增绑定。 */
    Map<String, State> current();
}
