package cc.guyimaple.yingzhao;

import jakarta.persistence.Column;
import jakarta.persistence.Embeddable;
import jakarta.persistence.EmbeddedId;
import jakarta.persistence.Entity;
import org.hibernate.annotations.ColumnTransformer;
import org.springframework.data.repository.CrudRepository;

@Entity
class CliDefinition {
    @Embeddable
    record Key(String program, String version) {}

    @EmbeddedId
    private Key id;

    @Column(columnDefinition = "jsonb", nullable = false)
    @ColumnTransformer(write = "cast(? as jsonb)")
    private String catalog;

    protected CliDefinition() {}

    CliDefinition(Key id, String catalog) {
        this.id = id;
        this.catalog = catalog;
    }

    String catalog() {
        return catalog;
    }
}

interface Definitions extends CrudRepository<CliDefinition, CliDefinition.Key> {}
