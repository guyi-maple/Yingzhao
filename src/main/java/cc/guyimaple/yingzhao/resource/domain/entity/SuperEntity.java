package cc.guyimaple.yingzhao.resource.domain.entity;

import jakarta.persistence.Column;
import jakarta.persistence.Id;
import jakarta.persistence.MappedSuperclass;
import lombok.Data;

/** 资源及其设备绑定共用同一个资源标识列。 */
@Data
@MappedSuperclass
public abstract class SuperEntity {
    @Id
    @Column(name = "resource_id", columnDefinition = "text")
    private String resourceId;
}
