package cc.guyimaple.yingzhao.resource.domain.repository;

import cc.guyimaple.yingzhao.resource.domain.entity.ResourceBinding;
import org.springframework.data.jpa.repository.JpaRepository;
import java.util.List;

/** 读写设备与资源的关联。 */
public interface Bindings extends JpaRepository<ResourceBinding, ResourceBinding.Key> {
    /** 批量读取一个资源的现有绑定，用于计算差异。 */
    List<ResourceBinding> findByResourceId(String resourceId);

    /** 获取设备重连或更新授权时需要的所有关联。 */
    List<ResourceBinding> findByClientId(String clientId);
}
