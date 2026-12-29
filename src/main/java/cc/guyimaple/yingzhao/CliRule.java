package cc.guyimaple.yingzhao;

import jakarta.persistence.Column;
import jakarta.persistence.Entity;
import jakarta.persistence.Id;
import org.hibernate.annotations.ColumnTransformer;
import org.springframework.data.repository.CrudRepository;

@Entity
class CliRule {
    @Id
    private String program;

    @Column(columnDefinition = "jsonb", nullable = false)
    @ColumnTransformer(write = "cast(? as jsonb)")
    private String definition;

    protected CliRule() {}

    CliRule(String program, String definition) {
        this.program = program;
        this.definition = definition;
    }

    String definition() {
        return definition;
    }
}

interface CliRules extends CrudRepository<CliRule, String> {}
