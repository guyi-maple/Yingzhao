package cc.guyimaple.yingzhao.resource.service.impl;

import cc.guyimaple.yingzhao.resource.domain.OpenResults;
import cc.guyimaple.yingzhao.resource.domain.dto.Definition;
import cc.guyimaple.yingzhao.resource.domain.entity.*;
import cc.guyimaple.yingzhao.resource.domain.repository.*;
import cc.guyimaple.yingzhao.resource.service.*;
import lombok.RequiredArgsConstructor;
import org.springframework.context.ApplicationEventPublisher;
import org.springframework.stereotype.Service;
import org.springframework.transaction.annotation.Transactional;
import tools.jackson.databind.JsonNode;
import tools.jackson.databind.ObjectMapper;

import java.util.*;
import java.util.stream.Collectors;

/** 通过事务写入资源和绑定，提交后按受影响设备重新计算授权。 */
@Service
@RequiredArgsConstructor
@Transactional(readOnly = true)
public class ResourceServiceImpl implements ResourceService {
    private final Resources resources;
    private final Bindings bindings;
    private final Fleet fleet;
    private final ObjectMapper json;
    private final ApplicationEventPublisher events;

    private static final String REVIEW = "请编辑并重新保存，确认直接返回结果";

    private boolean needsConfirmation(DeviceResource entity) {
        return OpenResults.direct(entity.getProtocolId()) && !Boolean.TRUE.equals(entity.getDirectResultConfirmed());
    }

    private Definition definition(DeviceResource entity) {
        return new Definition(entity.getResourceId(), entity.getName(), entity.getProtocolId(),
                json.readTree(entity.getOpenParams()), json.readTree(entity.getOperations()));
    }

    /** 两次批量读取后按资源归组，候选和已绑定设备使用相同的校验结果。 */
    @Override
    public List<View> list() {
        var online = fleet.current();
        var grouped = bindings.findAll().stream().collect(Collectors.groupingBy(ResourceBinding::getResourceId));
        return resources.findAll().stream().sorted(Comparator.comparing(DeviceResource::getResourceId))
                .map(entity -> {
                    var d = definition(entity);
                    boolean review = needsConfirmation(entity);
                    var blocked = new TreeMap<String,String>();
                    online.forEach((id,state) -> {
                        var reason = review ? REVIEW : Compatibility.reason(d, state.capabilities());
                        if (reason != null) blocked.put(id, reason);
                    });
                    var status = new TreeMap<String,String>();
                    for (var binding : grouped.getOrDefault(d.resourceId(), List.of())) {
                        String id = binding.getClientId();
                        var state = online.get(id);
                        status.put(id, state == null ? "离线" : blocked.getOrDefault(id, state.status()));
                    }
                    return new View(d, review, status, blocked);
                }).toList();
    }

    private DeviceResource existing(String id) {
        return resources.findById(id).orElseThrow(() -> new NoSuchElementException("资源不存在"));
    }

    private Set<String> clients(String id) {
        return bindings.findByResourceId(id).stream().map(ResourceBinding::getClientId).collect(Collectors.toSet());
    }

    private void check(Definition d, Set<String> ids, Map<String,Fleet.State> online) {
        for (var id : ids) {
            var state = online.get(id);
            String reason = state == null ? "设备离线" : Compatibility.reason(d, state.capabilities());
            if (reason != null) throw new IllegalArgumentException(id + " · " + reason);
        }
    }

    /** 定义必须符合已上报的能力，修改前复核全部绑定。 */
    @Override
    @Transactional
    public void save(Definition d, boolean create) {
        if (d.resourceId() == null || !d.resourceId().matches("[a-zA-Z0-9_-][a-zA-Z0-9_.-]*") || d.name() == null || d.name().isBlank()
                || d.protocolId() == null || d.protocolId().isBlank() || d.openParams() == null || !d.openParams().isObject()
                || d.operations() == null || !d.operations().isArray()) throw new IllegalArgumentException("资源字段不完整");
        if (create && resources.existsById(d.resourceId())) throw new IllegalArgumentException("资源标识已存在");
        var entity = create ? new DeviceResource() : existing(d.resourceId());
        var ids = clients(d.resourceId());
        var online = fleet.current();
        check(d, ids, online);
        if (ids.isEmpty()) {
            var reasons = online.values().stream().map(s -> Compatibility.reason(d, s.capabilities())).toList();
            if (reasons.stream().noneMatch(Objects::isNull)) {
                throw new IllegalArgumentException(reasons.stream().filter(r -> !r.startsWith("缺少协议"))
                        .findFirst().orElse("没有已上报该能力的在线设备"));
            }
        }
        entity.setResourceId(d.resourceId());
        entity.setName(d.name());
        entity.setProtocolId(d.protocolId());
        entity.setDirectResultConfirmed(OpenResults.direct(d.protocolId()));
        entity.setOpenParams(d.openParams().toString());
        entity.setOperations(d.operations().toString());
        resources.save(entity);
        events.publishEvent(new Changed(ids));
    }

    /** 由外键级联删除绑定，通知原绑定设备撤销资源。 */
    @Override
    @Transactional
    public void delete(String id) {
        var affected = clients(id);
        resources.delete(existing(id));
        events.publishEvent(new Changed(affected));
    }

    /** 先校验所有新增设备再写入差异，允许离线解绑。 */
    @Override
    @Transactional
    public void bind(String id, Set<String> ids) {
        var resource = existing(id);
        if (ids == null || ids.stream().anyMatch(Objects::isNull)) throw new IllegalArgumentException("缺少设备标识");
        var removed = clients(id);
        var added = new HashSet<>(ids);
        added.removeAll(removed);
        removed.removeAll(ids);
        if (!added.isEmpty() && needsConfirmation(resource)) throw new IllegalArgumentException(REVIEW);
        check(definition(resource), added, fleet.current());
        bindings.deleteAllById(removed.stream().map(device -> new ResourceBinding.Key(id, device)).toList());
        bindings.saveAll(added.stream().map(device -> {
            var b = new ResourceBinding();
            b.setResourceId(id);
            b.setClientId(device);
            b.setResource(resource);
            return b;
        }).toList());
        removed.addAll(added);
        events.publishEvent(new Changed(removed));
    }

    /** 设备能力变化时过滤不再兼容的绑定，恢复时自动重新授权。 */
    @Override
    public List<Definition> effective(String clientId, JsonNode capabilities) {
        var ids = bindings.findByClientId(clientId).stream().map(ResourceBinding::getResourceId).toList();
        if (ids.isEmpty()) return List.of();
        return resources.findAllById(ids).stream().filter(entity -> !needsConfirmation(entity)).map(this::definition)
                .filter(d -> Compatibility.reason(d, capabilities) == null)
                .sorted(Comparator.comparing(Definition::resourceId)).toList();
    }
}
