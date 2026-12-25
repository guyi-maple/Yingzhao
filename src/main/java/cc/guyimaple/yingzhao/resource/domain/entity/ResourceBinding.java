package cc.guyimaple.yingzhao.resource.domain.entity;

import jakarta.persistence.*;
import lombok.Data;
import lombok.EqualsAndHashCode;
import lombok.ToString;
import org.hibernate.annotations.OnDelete;
import org.hibernate.annotations.OnDeleteAction;

/** 以资源和设备组成联合主键，删除定义时同步清理绑定。 */
@Data
@EqualsAndHashCode(callSuper = true)
@Entity
@IdClass(ResourceBinding.Key.class)
public class ResourceBinding extends SuperEntity {
    /** 绑定的持久化标识。 */
    public record Key(String resourceId, String clientId) {}

    @Id
    @Column(columnDefinition = "text")
    private String clientId;

    @ToString.Exclude
    @EqualsAndHashCode.Exclude
    @ManyToOne(fetch = FetchType.LAZY)
    @OnDelete(action = OnDeleteAction.CASCADE)
    @JoinColumn(name = "resource_id", insertable = false, updatable = false)
    private DeviceResource resource;
}
