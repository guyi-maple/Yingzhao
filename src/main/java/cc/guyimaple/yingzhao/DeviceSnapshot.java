package cc.guyimaple.yingzhao;

import jakarta.persistence.Column;
import jakarta.persistence.Entity;
import jakarta.persistence.Id;
import org.hibernate.annotations.JdbcTypeCode;
import org.hibernate.type.SqlTypes;
import org.springframework.data.jpa.repository.JpaRepository;

import java.time.Instant;

@Entity
class DeviceSnapshot {
    @Id
    @Column(columnDefinition = "text")
    private String clientId;
    @Column(nullable = false, columnDefinition = "text")
    private String formatVersion;
    @JdbcTypeCode(SqlTypes.JSON)
    @Column(nullable = false, columnDefinition = "jsonb")
    private String capabilities;
    @Column(nullable = false)
    private Instant reportedAt;

    protected DeviceSnapshot() {}

    DeviceSnapshot(String clientId, String capabilities, Instant reportedAt) {
        this.clientId = clientId;
        this.formatVersion = "1.0";
        this.capabilities = capabilities;
        this.reportedAt = reportedAt;
    }
}

interface Snapshots extends JpaRepository<DeviceSnapshot, String> {}
