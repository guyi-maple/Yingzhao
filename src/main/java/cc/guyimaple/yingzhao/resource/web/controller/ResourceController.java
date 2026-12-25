package cc.guyimaple.yingzhao.resource.web.controller;

import cc.guyimaple.yingzhao.resource.domain.dto.Definition;
import cc.guyimaple.yingzhao.resource.service.ResourceService;
import jakarta.servlet.http.HttpServletRequest;
import lombok.RequiredArgsConstructor;
import org.springframework.http.HttpStatus;
import org.springframework.web.bind.annotation.*;
import org.springframework.web.server.ResponseStatusException;

import java.util.*;

/** 资源管理仅允许本机访问，不以设备令牌作为管理凭据。 */
@RestController
@RequestMapping("/api/resources")
@RequiredArgsConstructor
public class ResourceController {
    private final ResourceService service;

    /** 整体替换的目标设备标识集合。 */
    record Targets(Set<String> clientIds) {}

    /** 拒绝远端、跨站浏览器和通过代理转发的管理请求。 */
    @ModelAttribute
    void local(HttpServletRequest request) {
        var loopback = Set.of("127.0.0.1","localhost","::1","[::1]","0:0:0:0:0:0:0:1");
        String origin = request.getHeader("Origin");
        if (!loopback.contains(request.getRemoteAddr()) || !loopback.contains(request.getServerName())
                || request.getHeader("Forwarded") != null || request.getHeader("X-Forwarded-For") != null
                || request.getHeader("Authorization") != null
                || (origin != null && !origin.equals(request.getScheme() + "://" + request.getHeader("Host")))) {
            throw new ResponseStatusException(HttpStatus.FORBIDDEN);
        }
    }

    /** 获取定义及绑定状态。 */
    @GetMapping
    List<ResourceService.View> list() {
        return service.list();
    }

    /** 创建未绑定资源。 */
    @PostMapping
    @ResponseStatus(HttpStatus.CREATED)
    synchronized void create(@RequestBody Definition definition) {
        service.save(definition, true);
    }

    /** 保留原标识，替换定义并通知所有绑定设备。 */
    @PutMapping("/{id}")
    synchronized void update(@PathVariable String id, @RequestBody Definition definition) {
        if (!id.equals(definition.resourceId())) throw new IllegalArgumentException("不能修改资源标识");
        service.save(definition, false);
    }

    /** 删除资源和绑定。 */
    @DeleteMapping("/{id}")
    synchronized void delete(@PathVariable String id) {
        service.delete(id);
    }

    /** 以完整设备集合替换原有绑定。 */
    @PutMapping("/{id}/bindings")
    synchronized void bind(@PathVariable String id, @RequestBody Targets targets) {
        service.bind(id, targets.clientIds());
    }

    /** 返回可供管理页展示的校验失败原因。 */
    @ExceptionHandler(IllegalArgumentException.class)
    @ResponseStatus(HttpStatus.BAD_REQUEST)
    Map<String,String> invalid(IllegalArgumentException error) {
        return Map.of("message", error.getMessage());
    }

    /** 明确区分已删除的资源。 */
    @ExceptionHandler(NoSuchElementException.class)
    @ResponseStatus(HttpStatus.NOT_FOUND)
    Map<String,String> missing() {
        return Map.of("message", "资源不存在");
    }
}
