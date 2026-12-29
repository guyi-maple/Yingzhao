CREATE TABLE IF NOT EXISTS cli_rule (
    program varchar(128) PRIMARY KEY,
    definition jsonb NOT NULL
);
