package cc.guyimaple.yingzhao.resource.domain.repository;

import cc.guyimaple.yingzhao.resource.domain.entity.DeviceResource;
import org.springframework.data.jpa.repository.JpaRepository;

/** 按资源标识读写完整定义。 */
public interface Resources extends JpaRepository<DeviceResource, String> {}
