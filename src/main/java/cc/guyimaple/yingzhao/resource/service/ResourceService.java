package cc.guyimaple.yingzhao.resource.service;

import cc.guyimaple.yingzhao.resource.domain.dto.Definition;
import java.util.*;
import tools.jackson.databind.JsonNode;

/** 管理资源和设备授权。 */
public interface ResourceService {
    /** 管理页展示定义、现有绑定状态及禁止新增绑定的原因。 */
    record View(Definition definition, boolean needsConfirmation, Map<String,String> bindings, Map<String,String> incompatible) {}
    /** 事务提交后通知在线设备更新完整列表。 */
    record Changed(Set<String> clients) {}

    /** 汇总资源、绑定和设备兼容性。 */
    List<View> list();
    /** 创建定义或替换已存在的定义。 */
    void save(Definition definition, boolean create);
    /** 删除定义并撤销受影响设备的权限。 */
    void delete(String id);
    /** 校验新增设备后整体更新绑定。 */
    void bind(String id, Set<String> clientIds);
    /** 仅返回设备已绑定且当前可用的资源。 */
    List<Definition> effective(String clientId, JsonNode capabilities);
}
