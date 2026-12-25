package cc.guyimaple.yingzhao.resource.domain.entity;

import jakarta.persistence.Column;
import jakarta.persistence.Entity;
import lombok.Data;
import lombok.EqualsAndHashCode;
import lombok.ToString;
import org.hibernate.annotations.JdbcTypeCode;
import org.hibernate.type.SqlTypes;

/** 保存资源固定打开参数和操作授权，避免将参数写入日志。 */
@Data
@EqualsAndHashCode(callSuper = true)
@Entity
public class DeviceResource extends SuperEntity {
    @Column(nullable = false, columnDefinition = "text")
    private String name;
    @Column(nullable = false, columnDefinition = "text")
    private String protocolId;

    // 旧记录为 null，不能根据空操作列表推断管理员已授权读取结果。
    private Boolean directResultConfirmed;

    @ToString.Exclude
    @JdbcTypeCode(SqlTypes.JSON)
    @Column(nullable = false, columnDefinition = "jsonb")
    private String openParams;
    @ToString.Exclude
    @JdbcTypeCode(SqlTypes.JSON)
    @Column(nullable = false, columnDefinition = "jsonb")
    private String operations;
}
